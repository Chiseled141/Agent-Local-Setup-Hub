package plugins

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const (
	maxManifestBytes    int64 = 2 << 20
	maxArchiveBytes     int64 = 20 << 20
	maxBundleFiles            = 256
	maxBundleTotalBytes int64 = 20 << 20

	defaultGitHubArchiveBaseURL = "https://github.com"
	defaultGitHubAPIBaseURL     = "https://api.github.com"
)

var githubSlugPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// FetchOptions configures remote HTTP and GitHub source downloads.
type FetchOptions struct {
	HTTPClient           *http.Client
	GitHubArchiveBaseURL string
	GitHubAPIBaseURL     string
	AllowInsecureHTTP    bool
}

// GitHubRef identifies a repository, optional ref, and optional subpath on GitHub.
type GitHubRef struct {
	Owner   string
	Repo    string
	Ref     string
	Subpath string
}

type httpStatusError struct {
	URL        string
	StatusCode int
	Status     string
}

func (e *httpStatusError) Error() string {
	return fmt.Sprintf("HTTP %d (%s) fetching %s", e.StatusCode, e.Status, e.URL)
}

func (o FetchOptions) httpClient() *http.Client {
	if o.HTTPClient != nil {
		return o.HTTPClient
	}
	return &http.Client{
		Timeout: 30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("too many redirects")
			}
			_, err := ValidateRemoteURL(req.URL.String(), o.AllowInsecureHTTP)
			return err
		},
	}
}

func (o FetchOptions) archiveBaseURL() string {
	if strings.TrimSpace(o.GitHubArchiveBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(o.GitHubArchiveBaseURL), "/")
	}
	return defaultGitHubArchiveBaseURL
}

func (o FetchOptions) apiBaseURL() string {
	if strings.TrimSpace(o.GitHubAPIBaseURL) != "" {
		return strings.TrimRight(strings.TrimSpace(o.GitHubAPIBaseURL), "/")
	}
	return defaultGitHubAPIBaseURL
}

// ParseGitHubSource parses shorthand ("github:owner/repo[/subpath][#ref]") and
// GitHub repository URLs ("https://github.com/owner/repo[/tree/<ref>[/subpath]]").
func ParseGitHubSource(raw string) (*GitHubRef, bool) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil, false
	}

	if strings.HasPrefix(s, "github:") {
		rest := strings.TrimPrefix(s, "github:")
		ref := ""
		if idx := strings.IndexByte(rest, '#'); idx >= 0 {
			ref = strings.TrimSpace(rest[idx+1:])
			rest = rest[:idx]
		}
		rest = strings.Trim(rest, "/")
		parts := strings.Split(rest, "/")
		if len(parts) < 2 {
			return nil, false
		}
		owner := strings.TrimSpace(parts[0])
		repo := strings.TrimSuffix(strings.TrimSpace(parts[1]), ".git")
		if !validGitHubSlug(owner) || !validGitHubSlug(repo) || !validGitHubRef(ref) {
			return nil, false
		}
		subpath := ""
		if len(parts) > 2 {
			rawSub := strings.Join(parts[2:], "/")
			cleanSub, err := ValidateSafeRelPath(rawSub)
			if err != nil {
				return nil, false
			}
			subpath = cleanSub
		}
		return &GitHubRef{Owner: owner, Repo: repo, Ref: ref, Subpath: subpath}, true
	}

	if strings.HasPrefix(strings.ToLower(s), "https://") || strings.HasPrefix(strings.ToLower(s), "http://") {
		u, err := url.Parse(s)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") {
			return nil, false
		}
		trimmed := strings.Trim(u.Path, "/")
		if trimmed == "" {
			return nil, false
		}
		parts := strings.Split(trimmed, "/")
		if len(parts) < 2 {
			return nil, false
		}
		owner := parts[0]
		repo := strings.TrimSuffix(parts[1], ".git")
		if !validGitHubSlug(owner) || !validGitHubSlug(repo) {
			return nil, false
		}
		if len(parts) == 2 {
			ref := strings.TrimSpace(u.Fragment)
			if !validGitHubRef(ref) {
				return nil, false
			}
			return &GitHubRef{Owner: owner, Repo: repo, Ref: ref}, true
		}
		if len(parts) >= 4 && parts[2] == "tree" {
			ref := parts[3]
			if !validGitHubRef(ref) {
				return nil, false
			}
			subpath := ""
			if len(parts) > 4 {
				cleanSub, err := ValidateSafeRelPath(strings.Join(parts[4:], "/"))
				if err != nil {
					return nil, false
				}
				subpath = cleanSub
			}
			return &GitHubRef{Owner: owner, Repo: repo, Ref: ref, Subpath: subpath}, true
		}
	}

	return nil, false
}

func validGitHubSlug(s string) bool {
	return s != "" && s != "." && s != ".." && !strings.Contains(s, "..") && githubSlugPattern.MatchString(s)
}

func validGitHubRef(ref string) bool {
	if ref == "" {
		return true
	}
	if strings.Contains(ref, "..") || strings.ContainsAny(ref, " \t\r\n\x00?#\\") {
		return false
	}
	return !strings.HasPrefix(ref, "/") && !strings.HasSuffix(ref, "/")
}

// ValidateRemoteURL enforces HTTPS for non-loopback remote hosts, while allowing
// localhost/127.0.0.1/::1 HTTP for local testing and local servers.
func ValidateRemoteURL(rawURL string, allowInsecure bool) (*url.URL, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return nil, fmt.Errorf("invalid URL %q: %w", rawURL, err)
	}
	scheme := strings.ToLower(u.Scheme)
	if u.Host == "" {
		return nil, fmt.Errorf("invalid URL %q: missing host", rawURL)
	}
	switch scheme {
	case "https":
		return u, nil
	case "http":
		if allowInsecure || isLoopbackHostname(u.Hostname()) {
			return u, nil
		}
		return nil, fmt.Errorf("refusing insecure non-loopback http:// URL %q (use https://)", rawURL)
	default:
		return nil, fmt.Errorf("unsupported URL scheme %q (expected https:// or http://localhost)", u.Scheme)
	}
}

func isLoopbackHostname(host string) bool {
	h := strings.TrimSpace(host)
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

func isRemoteURL(s string) bool {
	lower := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "http://")
}

// FetchRawBytes loads raw bytes from a remote URL or local file path with strict size limits
// and symlink rejection. It returns (data, baseDir, baseURL, err).
func FetchRawBytes(ctx context.Context, source string, maxBytes int64, opts FetchOptions) ([]byte, string, string, error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return nil, "", "", fmt.Errorf("source path or URL cannot be empty")
	}
	if maxBytes <= 0 {
		maxBytes = maxManifestBytes
	}

	if isRemoteURL(source) {
		u, data, err := fetchRemoteBytes(ctx, source, maxBytes, opts)
		if err != nil {
			return nil, "", "", err
		}
		baseURL := u.ResolveReference(&url.URL{Path: "."}).String()
		return data, "", baseURL, nil
	}

	absPath, err := filepath.Abs(source)
	if err != nil {
		return nil, "", "", fmt.Errorf("resolve path %q: %w", source, err)
	}
	info, err := os.Lstat(absPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("stat %s: %w", absPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, "", "", fmt.Errorf("refusing symlink %s", absPath)
	}
	if !info.Mode().IsRegular() {
		return nil, "", "", fmt.Errorf("%s is not a regular file", absPath)
	}
	if info.Size() > maxBytes {
		return nil, "", "", fmt.Errorf("%s exceeds size limit (%d bytes)", absPath, maxBytes)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, "", "", fmt.Errorf("read %s: %w", absPath, err)
	}
	return data, filepath.Dir(absPath), "", nil
}

func fetchRemoteBytes(ctx context.Context, rawURL string, maxBytes int64, opts FetchOptions) (*url.URL, []byte, error) {
	u, err := ValidateRemoteURL(rawURL, opts.AllowInsecureHTTP)
	if err != nil {
		return nil, nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, nil, fmt.Errorf("build request for %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", "amb-plugin-fetcher/1")

	resp, err := opts.httpClient().Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch %s: %w", rawURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, nil, &httpStatusError{
			URL:        rawURL,
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, nil, fmt.Errorf("read response from %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, nil, fmt.Errorf("remote resource %s exceeds size limit (%d bytes)", rawURL, maxBytes)
	}
	return u, data, nil
}

// StageSource resolves a local path, GitHub reference, or remote HTTP/archive URL into a
// validated, regular-file staging directory. Callers must invoke cleanup when finished.
func StageSource(ctx context.Context, source string, opts FetchOptions) (stageDir string, cleanup func(), normalizedSource string, err error) {
	source = strings.TrimSpace(source)
	if source == "" {
		return "", nil, "", fmt.Errorf("plugin source cannot be empty")
	}

	stageDir, err = os.MkdirTemp("", "amb-plugin-stage-*")
	if err != nil {
		return "", nil, "", fmt.Errorf("create staging dir: %w", err)
	}
	cleanup = func() { _ = os.RemoveAll(stageDir) }
	fail := func(e error) (string, func(), string, error) {
		cleanup()
		return "", nil, "", e
	}

	if ghRef, ok := ParseGitHubSource(source); ok {
		normalized := fmt.Sprintf("github:%s/%s", ghRef.Owner, ghRef.Repo)
		if ghRef.Subpath != "" {
			normalized += "/" + ghRef.Subpath
		}
		if ghRef.Ref != "" {
			normalized += "#" + ghRef.Ref
		}
		if err := stageGitHubSource(ctx, ghRef, stageDir, opts); err != nil {
			return fail(err)
		}
		return stageDir, cleanup, normalized, nil
	}

	if isRemoteURL(source) {
		if err := stageRemoteURL(ctx, source, stageDir, opts); err != nil {
			return fail(err)
		}
		return stageDir, cleanup, source, nil
	}

	absPath, err := filepath.Abs(source)
	if err != nil {
		return fail(fmt.Errorf("resolve local source %q: %w", source, err))
	}
	if err := stageLocalSource(absPath, stageDir); err != nil {
		return fail(err)
	}
	return stageDir, cleanup, absPath, nil
}

func stageGitHubSource(ctx context.Context, gh *GitHubRef, stageDir string, opts FetchOptions) error {
	var data []byte
	var err error

	if gh.Ref != "" {
		archiveURL := fmt.Sprintf("%s/%s/%s/archive/%s.tar.gz",
			opts.archiveBaseURL(),
			url.PathEscape(gh.Owner),
			url.PathEscape(gh.Repo),
			escapePathSegments(gh.Ref),
		)
		_, data, err = fetchRemoteBytes(ctx, archiveURL, maxArchiveBytes, opts)
		var stErr *httpStatusError
		if err != nil && errors.As(err, &stErr) && stErr.StatusCode == http.StatusNotFound {
			apiURL := fmt.Sprintf("%s/repos/%s/%s/tarball/%s",
				opts.apiBaseURL(),
				url.PathEscape(gh.Owner),
				url.PathEscape(gh.Repo),
				escapePathSegments(gh.Ref),
			)
			_, data, err = fetchRemoteBytes(ctx, apiURL, maxArchiveBytes, opts)
		}
	} else {
		apiURL := fmt.Sprintf("%s/repos/%s/%s/tarball",
			opts.apiBaseURL(),
			url.PathEscape(gh.Owner),
			url.PathEscape(gh.Repo),
		)
		_, data, err = fetchRemoteBytes(ctx, apiURL, maxArchiveBytes, opts)
	}
	if err != nil {
		return err
	}

	return extractArchiveIntoStage(data, true, stageDir, gh.Subpath)
}

func stageRemoteURL(ctx context.Context, rawURL, stageDir string, opts FetchOptions) error {
	u, data, err := fetchRemoteBytes(ctx, rawURL, maxArchiveBytes, opts)
	if err != nil {
		return err
	}

	lowerPath := strings.ToLower(u.Path)
	isTarGz := strings.HasSuffix(lowerPath, ".tar.gz") ||
		strings.HasSuffix(lowerPath, ".tgz") ||
		(len(data) >= 2 && data[0] == 0x1f && data[1] == 0x8b)
	isZip := strings.HasSuffix(lowerPath, ".zip") ||
		(len(data) >= 4 && data[0] == 'P' && data[1] == 'K' && (data[2] == 3 || data[2] == 5))

	switch {
	case isTarGz:
		return extractArchiveIntoStage(data, true, stageDir, "")
	case isZip:
		return extractArchiveIntoStage(data, false, stageDir, "")
	default:
		if int64(len(data)) > maxManifestBytes {
			return fmt.Errorf("manifest from %s exceeds size limit (%d bytes)", rawURL, maxManifestBytes)
		}
		if _, err := ParseManifest(data); err != nil {
			return fmt.Errorf("manifest from %s: %w", rawURL, err)
		}
		fileName := "amb-plugin.yaml"
		if strings.HasSuffix(lowerPath, ".json") {
			fileName = "amb-plugin.json"
		}
		return os.WriteFile(filepath.Join(stageDir, fileName), data, 0o644)
	}
}

func stageLocalSource(absPath, stageDir string) error {
	info, err := os.Lstat(absPath)
	if err != nil {
		return fmt.Errorf("stat %s: %w", absPath, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("symlinks are not permitted in plugin sources (%s)", absPath)
	}

	if info.IsDir() {
		return copyDirSafe(absPath, stageDir)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("plugin source %s must be a directory or regular manifest file", absPath)
	}
	if isPluginArchiveExt(absPath) {
		if info.Size() > maxArchiveBytes {
			return fmt.Errorf("plugin archive %s exceeds size limit (%d bytes)", absPath, maxArchiveBytes)
		}
		data, err := os.ReadFile(absPath)
		if err != nil {
			return fmt.Errorf("read plugin archive %s: %w", absPath, err)
		}
		return extractArchiveIntoStage(data, false, stageDir, "")
	}
	if info.Size() > maxManifestBytes {
		return fmt.Errorf("manifest %s exceeds size limit (%d bytes)", absPath, maxManifestBytes)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return fmt.Errorf("read manifest %s: %w", absPath, err)
	}
	m, err := ParseManifest(data)
	if err != nil {
		return err
	}

	destName := "amb-plugin.yaml"
	if strings.EqualFold(filepath.Ext(absPath), ".json") {
		destName = "amb-plugin.json"
	}
	if err := os.WriteFile(filepath.Join(stageDir, destName), data, 0o644); err != nil {
		return err
	}

	baseDir := filepath.Dir(absPath)
	fileCount := 1
	totalBytes := int64(len(data))
	for _, sk := range m.Skills {
		if sk.Path == "" {
			continue
		}
		relFS := filepath.FromSlash(sk.Path)
		srcSkill := filepath.Join(baseDir, relFS)
		if err := ensureContainedPath(baseDir, srcSkill); err != nil {
			return fmt.Errorf("skill %q path %q: %w", sk.Slug, sk.Path, err)
		}
		skInfo, err := os.Lstat(srcSkill)
		if err != nil {
			return fmt.Errorf("skill %q file %s: %w", sk.Slug, srcSkill, err)
		}
		if skInfo.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("skill %q file %s must not be a symlink", sk.Slug, srcSkill)
		}
		if !skInfo.Mode().IsRegular() {
			return fmt.Errorf("skill %q file %s must be a regular file", sk.Slug, srcSkill)
		}
		fileCount++
		totalBytes += skInfo.Size()
		if fileCount > maxBundleFiles {
			return fmt.Errorf("plugin bundle exceeds file count limit (%d)", maxBundleFiles)
		}
		if totalBytes > maxBundleTotalBytes {
			return fmt.Errorf("plugin bundle exceeds total size limit (%d bytes)", maxBundleTotalBytes)
		}
		dstSkill := filepath.Join(stageDir, relFS)
		if err := copyRegularFile(srcSkill, dstSkill, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func extractArchiveIntoStage(data []byte, isTarGz bool, stageDir, subpath string) error {
	rawDir, err := os.MkdirTemp("", "amb-plugin-unpack-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(rawDir)

	if isTarGz {
		if err := extractTarGzSafe(bytes.NewReader(data), rawDir); err != nil {
			return err
		}
	} else {
		if err := extractZipSafe(data, rawDir); err != nil {
			return err
		}
	}

	root := unwrapSingleTopLevelDir(rawDir)
	if subpath != "" {
		subTarget := filepath.Join(root, filepath.FromSlash(subpath))
		if err := ensureContainedPath(root, subTarget); err != nil {
			return fmt.Errorf("subpath %q: %w", subpath, err)
		}
		info, err := os.Lstat(subTarget)
		if err != nil {
			return fmt.Errorf("subpath %q not found in archive: %w", subpath, err)
		}
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return fmt.Errorf("subpath %q must be a regular directory", subpath)
		}
		root = subTarget
	}

	return copyDirSafe(root, stageDir)
}

func unwrapSingleTopLevelDir(dir string) string {
	if hasAnyRecognizedPluginManifest(dir) {
		return dir
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || !entries[0].IsDir() {
		return dir
	}
	return filepath.Join(dir, entries[0].Name())
}

func extractTarGzSafe(r io.Reader, destDir string) error {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return fmt.Errorf("open gzip archive: %w", err)
	}
	defer gz.Close()

	tr := tar.NewReader(gz)
	var fileCount int
	var totalBytes int64

	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read tar archive: %w", err)
		}

		switch hdr.Typeflag {
		case tar.TypeXHeader, tar.TypeXGlobalHeader, tar.TypeGNULongName, tar.TypeGNULongLink:
			continue
		case tar.TypeSymlink, tar.TypeLink:
			return fmt.Errorf("symlinks and hardlinks are not permitted in plugin archives (%s)", hdr.Name)
		case tar.TypeDir:
			clean, err := sanitizeArchiveEntryPath(hdr.Name)
			if err != nil {
				return err
			}
			if clean == "." || clean == "" {
				continue
			}
			target := filepath.Join(destDir, filepath.FromSlash(clean))
			if err := ensureContainedPath(destDir, target); err != nil {
				return err
			}
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			clean, err := sanitizeArchiveEntryPath(hdr.Name)
			if err != nil {
				return err
			}
			if clean == "." || clean == "" {
				continue
			}
			target := filepath.Join(destDir, filepath.FromSlash(clean))
			if err := ensureContainedPath(destDir, target); err != nil {
				return err
			}
			fileCount++
			if fileCount > maxBundleFiles {
				return fmt.Errorf("plugin archive exceeds maximum file count (%d)", maxBundleFiles)
			}
			if hdr.Size < 0 || totalBytes+hdr.Size > maxBundleTotalBytes {
				return fmt.Errorf("plugin archive exceeds maximum uncompressed size (%d bytes)", maxBundleTotalBytes)
			}
			written, err := writeLimitedFile(target, tr, maxBundleTotalBytes-totalBytes)
			if err != nil {
				return err
			}
			totalBytes += written
		default:
			return fmt.Errorf("unsupported tar entry type %q for %s", hdr.Typeflag, hdr.Name)
		}
	}
	return nil
}

func extractZipSafe(data []byte, destDir string) error {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return fmt.Errorf("open zip archive: %w", err)
	}

	var fileCount int
	var totalBytes int64

	for _, f := range zr.File {
		mode := f.Mode()
		if mode&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not permitted in plugin archives (%s)", f.Name)
		}
		clean, err := sanitizeArchiveEntryPath(f.Name)
		if err != nil {
			return err
		}
		if clean == "." || clean == "" {
			continue
		}
		target := filepath.Join(destDir, filepath.FromSlash(clean))
		if err := ensureContainedPath(destDir, target); err != nil {
			return err
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}

		fileCount++
		if fileCount > maxBundleFiles {
			return fmt.Errorf("plugin archive exceeds maximum file count (%d)", maxBundleFiles)
		}
		if f.UncompressedSize64 > uint64(maxBundleTotalBytes-totalBytes) {
			return fmt.Errorf("plugin archive exceeds maximum uncompressed size (%d bytes)", maxBundleTotalBytes)
		}
		rc, err := f.Open()
		if err != nil {
			return fmt.Errorf("open zip entry %s: %w", f.Name, err)
		}
		written, writeErr := writeLimitedFile(target, rc, maxBundleTotalBytes-totalBytes)
		_ = rc.Close()
		if writeErr != nil {
			return writeErr
		}
		totalBytes += written
	}
	return nil
}

func sanitizeArchiveEntryPath(name string) (string, error) {
	if strings.ContainsRune(name, '\x00') || strings.ContainsRune(name, '\\') {
		return "", fmt.Errorf("unsafe archive entry path %q", name)
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" || trimmed == "." || trimmed == "./" {
		return ".", nil
	}
	if strings.HasPrefix(trimmed, "/") || (len(trimmed) >= 2 && trimmed[1] == ':') {
		return "", fmt.Errorf("absolute archive entry path %q is not permitted", name)
	}
	for _, seg := range strings.Split(trimmed, "/") {
		if seg == ".." {
			return "", fmt.Errorf("archive entry path %q escapes destination", name)
		}
	}
	clean := path.Clean(strings.TrimSuffix(trimmed, "/"))
	if clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return "", fmt.Errorf("archive entry path %q escapes destination", name)
	}
	return clean, nil
}

func writeLimitedFile(target string, r io.Reader, remainingBudget int64) (int64, error) {
	if remainingBudget < 0 {
		return 0, fmt.Errorf("plugin bundle exceeds total size limit (%d bytes)", maxBundleTotalBytes)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return 0, err
	}
	f, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return 0, err
	}
	n, copyErr := io.Copy(f, io.LimitReader(r, remainingBudget+1))
	closeErr := f.Close()
	if copyErr != nil {
		return 0, copyErr
	}
	if closeErr != nil {
		return 0, closeErr
	}
	if n > remainingBudget {
		return 0, fmt.Errorf("plugin bundle exceeds total size limit (%d bytes)", maxBundleTotalBytes)
	}
	return n, nil
}

func copyDirSafe(srcDir, dstDir string) error {
	var fileCount int
	var totalBytes int64

	return filepath.WalkDir(srcDir, func(p string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if p == srcDir {
			return nil
		}
		info, err := os.Lstat(p)
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are not permitted in plugin bundles (%s)", p)
		}

		name := d.Name()
		if d.IsDir() && (name == ".git" || name == "node_modules") {
			return filepath.SkipDir
		}

		rel, err := filepath.Rel(srcDir, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dstDir, rel)
		if err := ensureContainedPath(dstDir, target); err != nil {
			return err
		}

		if info.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("unsupported non-regular file %s in plugin bundle", p)
		}

		fileCount++
		totalBytes += info.Size()
		if fileCount > maxBundleFiles {
			return fmt.Errorf("plugin bundle exceeds file count limit (%d)", maxBundleFiles)
		}
		if totalBytes > maxBundleTotalBytes {
			return fmt.Errorf("plugin bundle exceeds total size limit (%d bytes)", maxBundleTotalBytes)
		}
		return copyRegularFile(p, target, 0o644)
	})
}

func copyRegularFile(src, dst string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, mode)
}

func ensureContainedPath(baseDir, target string) error {
	absBase, err := filepath.Abs(baseDir)
	if err != nil {
		return err
	}
	absTarget, err := filepath.Abs(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(absBase, absTarget)
	if err != nil {
		return err
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %s escapes %s", target, baseDir)
	}
	return nil
}

func escapePathSegments(p string) string {
	parts := strings.Split(p, "/")
	for i, seg := range parts {
		parts[i] = url.PathEscape(seg)
	}
	return strings.Join(parts, "/")
}
