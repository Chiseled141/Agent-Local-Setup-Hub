package plugins

import (
	"os"
	"path/filepath"
	"sort"

	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/platform"
	"github.com/Chiseled141/Agent-Local-Setup-Hub/internal/registry"
)

// PluginMCP defines the local MCP bridge configuration paired with an app plugin.
type PluginMCP struct {
	ServerName     string            `json:"server_name"`
	Transport      string            `json:"transport"`
	Command        string            `json:"command,omitempty"`
	Args           []string          `json:"args,omitempty"`
	URL            string            `json:"url,omitempty"`
	Env            map[string]string `json:"env,omitempty"`
	Headers        map[string]string `json:"headers,omitempty"`
	TimeoutSeconds int               `json:"timeout_seconds,omitempty"`
	RequiresConfig bool              `json:"requires_config"`
	ConfigHint     string            `json:"config_hint,omitempty"`
}

// PluginSkill defines an optional companion SKILL.md bundle tailored to a plugin app.
type PluginSkill struct {
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Content     string `json:"content"`
}

// PluginStatus describes a curated desktop app bridge plugin, local detection state,
// and whether its MCP server is registered/enabled in amb.
type PluginStatus struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Category     string       `json:"category"`
	Icon         string       `json:"icon"`
	Mono         bool         `json:"mono"`
	Description  string       `json:"description"`
	BridgeType   string       `json:"bridge_type"`
	HostSetup    string       `json:"host_setup"`
	PlatformNote string       `json:"platform_note,omitempty"`
	Detected     bool         `json:"detected"`
	Location     string       `json:"location,omitempty"`
	Configured   bool         `json:"configured"`
	Enabled      bool         `json:"enabled"`
	Status       string       `json:"status"` // "active", "disabled", "detected", "not installed"
	MCP          PluginMCP    `json:"mcp"`
	Skill        *PluginSkill `json:"skill,omitempty"`
	Tags         []string     `json:"tags,omitempty"`
}

type pluginProbe struct {
	id           string
	name         string
	category     string
	icon         string
	mono         bool
	description  string
	bridgeType   string
	hostSetup    string
	platformNote string
	bins           []string
	apps           []string
	darwinAppGlobs []string
	detectDirs     []string
	mcp          PluginMCP
	skill        *PluginSkill
	tags         []string
}

var appPluginProbes = []pluginProbe{
	{
		id:          "blender",
		name:        "Blender",
		category:    "3D & VFX",
		icon:        "/icons/blender.svg",
		mono:        false,
		description: "Inspect 3D scenes, create/modify meshes, materials, lighting, and run Blender Python ops.",
		bridgeType:  "Python Addon + MCP",
		hostSetup:   "Install the Blender MCP Python addon in Blender -> Preferences -> Add-ons, enable it, and click Connect in the 3D Viewport sidebar (N panel).",
		bins:        []string{"blender"},
		apps:        []string{"Blender"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Blender"),
			filepath.Join(".config", "blender"),
		},
		mcp: PluginMCP{
			ServerName:     "blender",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"blender-mcp"},
			RequiresConfig: false,
		},
		skill: &PluginSkill{
			Slug:        "blender-3d",
			Name:        "Blender 3D Workflow",
			Description: "Inspect Blender scenes first and make safe, non-destructive 3D edits.",
			Content: `---
name: Blender 3D Workflow
description: Inspect Blender scenes first and make safe, non-destructive 3D edits.
---

# Blender 3D Workflow

When working in Blender through Agent Hub:

1. **Inspect scene state first**: Query existing collections, objects, transforms, units, and materials before creating or modifying geometry.
2. **Work non-destructively**: Use clean naming, dedicated collections, and modifiers instead of destructively deleting user assets without confirmation.
3. **Verify coordinates & scale**: Confirm object dimensions, parenting, and origin points after changes, and capture a viewport preview when validating visual edits.
`,
		},
		tags: []string{"3d", "bpy", "modeling", "render"},
	},
	{
		id:          "unity",
		name:        "Unity",
		category:    "Game Engine",
		icon:        "/icons/unity.svg",
		mono:        true,
		description: "Read scene hierarchies, console logs, GameObjects, components, and run Editor playmode checks.",
		bridgeType:  "UPM C# Package + MCP",
		hostSetup:   "Open Window -> Package Manager -> + -> Add package from git URL in your Unity project to install the Unity MCP UPM package, then open its local bridge window.",
		bins:        []string{"unity-editor"},
		apps:        []string{"Unity Hub", "Unity"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "UnityHub"),
			filepath.Join(".config", "unity3d"),
		},
		mcp: PluginMCP{
			ServerName:     "unity",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"--from", "mcpforunityserver", "mcp-for-unity"},
			RequiresConfig: false,
		},
		skill: &PluginSkill{
			Slug:        "unity-editor",
			Name:        "Unity Editor Bridge",
			Description: "Inspect scenes and console logs, check C# compilation, and confirm destructive changes.",
			Content: `---
name: Unity Editor Bridge
description: Inspect scenes and console logs, check C# compilation, and confirm destructive changes.
---

# Unity Editor Bridge

When working with Unity through Agent Hub:

1. **Read before editing**: Inspect the active scene hierarchy, serialized components, and Editor Console logs before modifying GameObjects or C# scripts.
2. **Verify compilation**: After editing C# files under Assets/, check Unity Console output for compiler errors or warnings before entering Play Mode.
3. **Protect project assets**: Ask for explicit confirmation before deleting scenes, prefabs, ScriptableObjects, or GameObjects with child hierarchies.
`,
		},
		tags: []string{"unity", "csharp", "game", "upm"},
	},
	{
		id:           "autocad",
		name:         "AutoCAD",
		category:     "CAD",
		icon:         "/icons/autocad.svg",
		mono:         true,
		description:  "Automate CAD drafting, layer inspection, and DXF/AutoLISP drawing generation workflows.",
		bridgeType:   "COM / DXF Bridge + MCP",
		hostSetup:    "On Windows, enable the local COM / .NET bridge while AutoCAD is open. On macOS, point the bridge to your DXF/AutoLISP workspace folder so agents generate or edit drawings cleanly.",
		platformNote: "Live COM/.NET control is Windows-focused; on macOS prefer DXF/AutoLISP workflows or FreeCAD.",
		bins:           []string{"acad"},
		apps:           []string{"AutoCAD", "AutoCAD 2026", "AutoCAD 2025", "AutoCAD 2024", "AutoCAD LT"},
		darwinAppGlobs: []string{"/Applications/Autodesk/AutoCAD*", "/Applications/Autodesk"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Autodesk"),
		},
		mcp: PluginMCP{
			ServerName:     "autocad",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"autocad-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Configure your Windows COM bridge or local DXF/AutoLISP workspace command",
		},
		skill: &PluginSkill{
			Slug:        "cad-drafting",
			Name:        "CAD Drafting Safety",
			Description: "Preserve drawing units, layers, and coordinates when generating or modifying CAD drawings.",
			Content: `---
name: CAD Drafting Safety
description: Preserve drawing units, layers, and coordinates when generating or modifying CAD drawings.
---

# CAD Drafting Safety

1. **Preserve drawing standards**: Check existing drawing units (mm/m/in), coordinate origin, and layer naming conventions before adding entities.
2. **Never overwrite source drawings blindly**: Keep a backup copy before mutating existing .dwg/.dxf files, and write automated edits to a versioned output or dedicated layer when possible.
3. **Verify geometry bounds**: Double-check closed polylines, tolerances, block references, and text annotations after scripted drafting changes.
`,
		},
		tags: []string{"cad", "dwg", "dxf", "autodesk"},
	},
	{
		id:          "godot",
		name:        "Godot",
		category:    "Game Engine",
		icon:        "/icons/godot.svg",
		mono:        false,
		description: "Manage Godot scenes, GDScript files, node trees, project settings, and headless runs.",
		bridgeType:  "EditorPlugin + MCP",
		hostSetup:   "Enable the Godot MCP addon in Project -> Project Settings -> Plugins for live scene-tree edits, or use CLI headless mode for project scripts and tests.",
		bins:        []string{"godot", "godot4"},
		apps:        []string{"Godot", "Godot_mono"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Godot"),
			filepath.Join(".config", "godot"),
		},
		mcp: PluginMCP{
			ServerName:     "godot",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "godot-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Optionally set GODOT_PATH env var if godot is not on your PATH",
		},
		skill: &PluginSkill{
			Slug:        "godot-engine",
			Name:        "Godot Scene & GDScript",
			Description: "Inspect .tscn/.gd structure, preserve node paths and signals, and verify changes.",
			Content: `---
name: Godot Scene & GDScript
description: Inspect .tscn/.gd structure, preserve node paths and signals, and verify changes.
---

# Godot Scene & GDScript

1. **Inspect scenes and scripts first**: Read project.godot, relevant .tscn node trees, and attached .gd scripts before renaming nodes or modifying signal connections.
2. **Keep typed GDScript & paths valid**: Update any @onready paths, signal connections, or autoload references consistently when restructuring scenes.
3. **Verify headless or Editor output**: Run scene/script checks cleanly and confirm no parser or runtime errors remain in Godot output.
`,
		},
		tags: []string{"godot", "gdscript", "game"},
	},
	{
		id:          "unreal",
		name:        "Unreal Engine",
		category:    "Game Engine",
		icon:        "/icons/unreal.svg",
		mono:        true,
		description: "Control Unreal Editor actors, level blueprints, Python scripting, and Remote Control props.",
		bridgeType:  "Editor Plugin + MCP",
		hostSetup:   "Enable Python Editor Script Plugin and Remote Control API in Edit -> Plugins inside Unreal Editor, then add the Unreal MCP plugin to your project's Plugins/ folder.",
		bins:        []string{"UnrealEditor"},
		apps:        []string{"Epic Games Launcher", "UnrealEditor"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Epic"),
		},
		mcp: PluginMCP{
			ServerName:     "unreal",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"unreal-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Verify the Unreal Editor Python/Remote Control bridge port and command",
		},
		tags: []string{"unreal", "ue5", "game"},
	},
	{
		id:          "freecad",
		name:        "FreeCAD",
		category:    "CAD",
		icon:        "/icons/freecad.svg",
		mono:        true,
		description: "Create parametric solids, sketches, assemblies, and STEP/STL exports in FreeCAD.",
		bridgeType:  "Python Workbench + MCP",
		hostSetup:   "Copy the FreeCAD MCP addon into FreeCAD's Mod directory (~/Library/Application Support/FreeCAD/Mod on macOS) and start the local RPC server from the FreeCAD workbench.",
		bins:        []string{"freecad", "freecadcmd"},
		apps:        []string{"FreeCAD"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "FreeCAD"),
			filepath.Join(".config", "FreeCAD"),
		},
		mcp: PluginMCP{
			ServerName:     "freecad",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"freecad-mcp"},
			RequiresConfig: false,
		},
		tags: []string{"cad", "parametric", "step", "stl"},
	},
	{
		id:          "figma",
		name:        "Figma",
		category:    "Design",
		icon:        "/icons/figma.svg",
		mono:        false,
		description: "Read frames, design tokens, components, and Dev Mode CSS/layout context from Figma.",
		bridgeType:  "Dev Mode / Token + MCP",
		hostSetup:   "Either turn on Figma Desktop's local Dev Mode MCP server (http://127.0.0.1:3845/mcp via HTTP transport) or store a Figma token with amb secret set FIGMA_API_KEY.",
		apps:        []string{"Figma"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Figma"),
			filepath.Join(".config", "Figma"),
		},
		mcp: PluginMCP{
			ServerName:     "figma",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "figma-developer-mcp", "--stdio"},
			Env:            map[string]string{"FIGMA_API_KEY": "${secret:FIGMA_API_KEY}"},
			RequiresConfig: true,
			ConfigHint:     "Store FIGMA_API_KEY via \"amb secret set FIGMA_API_KEY\" or switch to HTTP for Figma Desktop Dev Mode (http://127.0.0.1:3845/mcp)",
		},
		tags: []string{"design", "ui", "tokens"},
	},
	{
		id:          "obsidian",
		name:        "Obsidian",
		category:    "Knowledge",
		icon:        "/icons/obsidian.svg",
		mono:        false,
		description: "Search markdown notes, backlinks, frontmatter, and write structured notes to a local vault.",
		bridgeType:  "Local Vault + MCP",
		hostSetup:   "Point the server directly at your local Obsidian vault folder (no in-app plugin required), or pair with Obsidian's Local REST API community plugin.",
		apps:        []string{"Obsidian"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "obsidian"),
			filepath.Join(".config", "obsidian"),
		},
		mcp: PluginMCP{
			ServerName:     "obsidian",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "mcp-obsidian", "/path/to/vault"},
			RequiresConfig: true,
			ConfigHint:     "Replace /path/to/vault with your local Obsidian vault directory",
		},
		tags: []string{"markdown", "notes", "vault"},
	},
	{
		id:             "photoshop",
		name:           "Adobe Photoshop",
		category:       "Design",
		icon:           "/icons/photoshop.svg",
		mono:           false,
		description:    "Automate document layers, masks, smart objects, filters, and asset exports in Photoshop.",
		bridgeType:     "UXP Plugin + MCP",
		hostSetup:      "Install and connect the UXP companion plugin inside Adobe Photoshop (Plugins -> Development / UXP Developer Tool) listening for the local MCP bridge.",
		darwinAppGlobs: []string{"/Applications/Adobe Photoshop*"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Adobe"),
		},
		mcp: PluginMCP{
			ServerName:     "photoshop",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "photoshop-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Ensure the UXP Photoshop bridge plugin is loaded and confirm the package command",
		},
		tags: []string{"adobe", "layers", "image", "design"},
	},
	{
		id:             "after-effects",
		name:           "Adobe After Effects",
		category:       "Video & Audio",
		icon:           "/icons/aftereffects.svg",
		mono:           false,
		description:    "Create compositions, keyframes, expressions, text layers, and render queue tasks.",
		bridgeType:     "ExtendScript / CEP + MCP",
		hostSetup:      "Enable Allow Scripts to Write Files and Access Network in After Effects Preferences -> Scripting & Expressions and activate the local CEP/ExtendScript bridge.",
		darwinAppGlobs: []string{"/Applications/Adobe After Effects*"},
		mcp: PluginMCP{
			ServerName:     "after-effects",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "after-effects-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Configure your After Effects CEP/ExtendScript bridge folder and command",
		},
		tags: []string{"adobe", "motion", "vfx", "video"},
	},
	{
		id:             "premiere-pro",
		name:           "Adobe Premiere Pro",
		category:       "Video & Audio",
		icon:           "/icons/premiere.svg",
		mono:           false,
		description:    "Inspect timelines, place cuts and transitions, adjust audio tracks, and batch-export clips.",
		bridgeType:     "UXP / CEP Bridge + MCP",
		hostSetup:      "Enable the Premiere Pro CEP/UXP bridge extension in Window -> Extensions while your project sequence is open.",
		darwinAppGlobs: []string{"/Applications/Adobe Premiere Pro*"},
		mcp: PluginMCP{
			ServerName:     "premiere-pro",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "premiere-pro-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Verify your Premiere Pro CEP/UXP bridge command and workspace settings",
		},
		tags: []string{"adobe", "editing", "timeline", "video"},
	},
	{
		id:             "davinci-resolve",
		name:           "DaVinci Resolve",
		category:       "Video & Audio",
		icon:           "/icons/davinciresolve.svg",
		mono:           true,
		description:    "Manage timelines, clips, color grades, markers, and render jobs via Resolve Scripting API.",
		bridgeType:     "Python Scripting API + MCP",
		hostSetup:      "In DaVinci Resolve Preferences -> System -> General, set External scripting using = Local, keep Resolve open, and launch the Python scripting MCP server.",
		apps:           []string{"DaVinci Resolve"},
		darwinAppGlobs: []string{"/Applications/DaVinci Resolve"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Blackmagic Design", "DaVinci Resolve"),
		},
		mcp: PluginMCP{
			ServerName:     "davinci-resolve",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"davinci-resolve-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Set External scripting using = Local in DaVinci Resolve Preferences and verify RESOLVE_SCRIPT_API paths",
		},
		tags: []string{"video", "color", "editing", "blackmagic"},
	},
	{
		id:             "ableton",
		name:           "Ableton Live",
		category:       "Video & Audio",
		icon:           "/icons/ableton.svg",
		mono:           true,
		description:    "Control Live tracks, MIDI clips, tempo, instruments, devices, and arrangement transport.",
		bridgeType:     "Remote Script + MCP",
		hostSetup:      "Copy the AbletonMCP MIDI Remote Script folder into Ableton's Remote Scripts directory, then select it as a Control Surface in Settings -> Link, Tempo & MIDI.",
		darwinAppGlobs: []string{"/Applications/Ableton Live*.app"},
		detectDirs: []string{
			filepath.Join("Library", "Preferences", "Ableton"),
		},
		mcp: PluginMCP{
			ServerName:     "ableton",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"ableton-mcp"},
			RequiresConfig: false,
		},
		skill: &PluginSkill{
			Slug:        "ableton-production",
			Name:        "Ableton Live Session",
			Description: "Inspect Live tracks, tempo, and clips before editing MIDI or device parameters.",
			Content: `---
name: Ableton Live Session
description: Inspect Live tracks, tempo, and clips before editing MIDI or device parameters.
---

# Ableton Live Session

When automating Ableton Live through Agent Hub:

1. **Inspect session context first**: Read current tempo, time signature, track names, armed state, and existing clip slots before writing MIDI or triggering playback.
2. **Use non-destructive clips**: Create new scenes or empty clip slots instead of overwriting recorded audio/MIDI clips without confirmation.
3. **Keep levels safe**: Avoid sudden extreme gain, feedback, or master volume boosts when modifying device parameters.
`,
		},
		tags: []string{"audio", "daw", "midi", "music"},
	},
	{
		id:          "obs",
		name:        "OBS Studio",
		category:    "Video & Audio",
		icon:        "/icons/obs.svg",
		mono:        true,
		description: "Switch scenes, toggle sources, manage audio mixers, and control recording/streaming.",
		bridgeType:  "obs-websocket + MCP",
		hostSetup:   "In OBS Studio open Tools -> WebSocket Server Settings, enable Enable WebSocket server (default port 4455), and store its password via amb secret set OBS_PASSWORD.",
		bins:        []string{"obs"},
		apps:        []string{"OBS"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "obs-studio"),
			filepath.Join(".config", "obs-studio"),
		},
		mcp: PluginMCP{
			ServerName:     "obs",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "obs-mcp"},
			Env:            map[string]string{"OBS_WEBSOCKET_URL": "ws://127.0.0.1:4455", "OBS_WEBSOCKET_PASSWORD": "${secret:OBS_PASSWORD}"},
			RequiresConfig: true,
			ConfigHint:     "Enable OBS WebSocket v5 (port 4455) and store OBS_PASSWORD via \"amb secret set OBS_PASSWORD\"",
		},
		tags: []string{"streaming", "recording", "video", "websocket"},
	},
	{
		id:             "maya",
		name:           "Autodesk Maya",
		category:       "3D & VFX",
		icon:           "/icons/maya.svg",
		mono:           true,
		description:    "Query DAG scene nodes, rigs, keyframes, shaders, and execute Maya Python/MEL scripts.",
		bridgeType:     "Command Port + MCP",
		hostSetup:      "Open a local Maya Python commandPort (e.g. cmds.commandPort(name=':7001', sourceType='python')) in userSetup.py or the Script Editor before connecting.",
		bins:           []string{"maya"},
		apps:           []string{"Maya"},
		darwinAppGlobs: []string{"/Applications/Autodesk/maya*"},
		detectDirs: []string{
			filepath.Join("Library", "Preferences", "Autodesk", "maya"),
		},
		mcp: PluginMCP{
			ServerName:     "maya",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"maya-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Open a local Maya Python commandPort and verify host/port settings",
		},
		tags: []string{"3d", "animation", "rigging", "autodesk"},
	},
	{
		id:             "houdini",
		name:           "SideFX Houdini",
		category:       "3D & VFX",
		icon:           "/icons/houdini.svg",
		mono:           true,
		description:    "Inspect SOP/DOP node networks, parameters, PDG cooks, and procedural HDA graphs.",
		bridgeType:     "Python HOM Bridge + MCP",
		hostSetup:      "Load the Houdini MCP shelf tool or hrpyc/HOM server inside Houdini so external Python calls can inspect and build node graphs on localhost.",
		bins:           []string{"houdini", "hython"},
		apps:           []string{"Houdini"},
		darwinAppGlobs: []string{"/Applications/Houdini"},
		detectDirs: []string{
			filepath.Join("Library", "Preferences", "houdini"),
		},
		mcp: PluginMCP{
			ServerName:     "houdini",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"houdini-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Start Houdini's local HOM/RPC bridge and confirm port configuration",
		},
		tags: []string{"3d", "vfx", "procedural", "sidefx"},
	},
	{
		id:          "roblox-studio",
		name:        "Roblox Studio",
		category:    "Game Engine",
		icon:        "/icons/robloxstudio.svg",
		mono:        true,
		description: "Edit Luau scripts, Workspace instances, lighting, properties, and playtest scenes.",
		bridgeType:  "Studio Plugin + MCP",
		hostSetup:   "Install the companion Roblox Studio MCP plugin into your local Plugins folder, enable Allow HTTP Requests in Game Settings if prompted, and toggle Connect in Studio.",
		apps:        []string{"RobloxStudio"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Roblox"),
		},
		mcp: PluginMCP{
			ServerName:     "roblox-studio",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "roblox-studio-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Install the matching Studio Plugin addon and confirm its local bridge port",
		},
		skill: &PluginSkill{
			Slug:        "roblox-luau",
			Name:        "Roblox Studio & Luau",
			Description: "Follow strict Luau types, client/server boundaries, and non-destructive Workspace edits.",
			Content: `---
name: Roblox Studio & Luau
description: Follow strict Luau types, client/server boundaries, and non-destructive Workspace edits.
---

# Roblox Studio & Luau

1. **Inspect DataModel services first**: Check ReplicatedStorage, ServerScriptService, StarterPlayerScripts, and Workspace hierarchy before adding or moving Instances.
2. **Respect security boundaries**: Never trust client-supplied values in RemoteEvents or RemoteFunctions without server-side validation.
3. **Verify scripts cleanly**: Write typed Luau (` + "`--!strict`" + `) and confirm playtest/Output logs are error-free after changes.
`,
		},
		tags: []string{"roblox", "luau", "game"},
	},
	{
		id:             "kicad",
		name:           "KiCad",
		category:       "CAD",
		icon:           "/icons/kicad.svg",
		mono:           true,
		description:    "Inspect schematics, PCB nets, DRC checks, BOMs, and export Gerber/STEP outputs.",
		bridgeType:     "PCB / Schematic API + MCP",
		hostSetup:      "Point the MCP bridge to your KiCad project directory (or enable the KiCad IPC API in KiCad 9+ Preferences -> Plugins) so agents can run DRC/exports and inspect layouts.",
		bins:           []string{"kicad", "kicad-cli"},
		apps:           []string{"KiCad"},
		darwinAppGlobs: []string{"/Applications/KiCad"},
		detectDirs: []string{
			filepath.Join("Library", "Preferences", "kicad"),
			filepath.Join(".config", "kicad"),
		},
		mcp: PluginMCP{
			ServerName:     "kicad",
			Transport:      "stdio",
			Command:        "uvx",
			Args:           []string{"kicad-mcp"},
			RequiresConfig: true,
			ConfigHint:     "Verify KiCad IPC API / kicad-cli path or project workspace env vars",
		},
		tags: []string{"pcb", "eda", "electronics", "cad"},
	},
	{
		id:           "xcode",
		name:         "Xcode",
		category:     "Apple & Mobile",
		icon:         "/icons/xcode.svg",
		mono:         true,
		description:  "Build iOS/macOS schemes, drive iOS Simulators, inspect UI trees, and capture screenshots.",
		bridgeType:   "xcodebuild / Simulator + MCP",
		hostSetup:    "Works directly against local Xcode, xcodebuild, and simctl without a separate IDE extension — select your active developer directory with xcode-select.",
		platformNote: "macOS only — requires Xcode and Command Line Tools.",
		bins:         []string{"xcodebuild"},
		apps:         []string{"Xcode"},
		detectDirs: []string{
			filepath.Join("Library", "Developer", "Xcode"),
		},
		mcp: PluginMCP{
			ServerName:     "xcode",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "xcodebuildmcp@latest"},
			RequiresConfig: false,
		},
		skill: &PluginSkill{
			Slug:        "xcode-apple",
			Name:        "Xcode & Simulator",
			Description: "Discover workspaces/schemes cleanly and keep Simulator builds fast and focused.",
			Content: `---
name: Xcode & Simulator
description: Discover workspaces/schemes cleanly and keep Simulator builds fast and focused.
---

# Xcode & Simulator

1. **Discover schemes & destinations first**: Inspect available .xcworkspace/.xcodeproj targets and booted Simulator UUIDs before running full builds.
2. **Use targeted builds and tests**: Pass specific test identifiers (` + "`-only-testing`" + `) during iteration, then verify full scheme tests once fixes settle.
3. **Check diagnostics & logs**: Inspect exact compiler diagnostics and Simulator UI state before modifying entitlements or provisioning settings.
`,
		},
		tags: []string{"ios", "macos", "swift", "simulator"},
	},
	{
		id:          "notion",
		name:        "Notion",
		category:    "Knowledge",
		icon:        "/icons/notion.svg",
		mono:        false,
		description: "Search Notion pages, databases, comments, and structured blocks via integration token.",
		bridgeType:  "Official API + MCP",
		hostSetup:   "Create a Notion internal integration, share target pages/databases with it, and store its token with amb secret set NOTION_TOKEN.",
		apps:        []string{"Notion"},
		detectDirs: []string{
			filepath.Join("Library", "Application Support", "Notion"),
			filepath.Join(".config", "Notion"),
		},
		mcp: PluginMCP{
			ServerName:     "notion",
			Transport:      "stdio",
			Command:        "npx",
			Args:           []string{"-y", "@notionhq/notion-mcp-server"},
			Env:            map[string]string{"NOTION_TOKEN": "${secret:NOTION_TOKEN}"},
			RequiresConfig: true,
			ConfigHint:     "Store NOTION_TOKEN via \"amb secret set NOTION_TOKEN\"",
		},
		tags: []string{"docs", "wiki", "databases", "knowledge"},
	},
}

// DetectAll scans locally installed creative/engineering host apps and correlates
// them with configured upstream MCP servers in cfg. It makes zero network calls.
func DetectAll(p platform.Adapter, cfg *registry.Config) []PluginStatus {
	home, _ := p.HomeDir()
	serversByName := make(map[string]registry.ServerConfig)
	if cfg != nil {
		for _, srv := range cfg.Servers {
			serversByName[srv.Name] = srv
		}
	}

	results := make([]PluginStatus, 0, len(appPluginProbes))
	for _, probe := range appPluginProbes {
		detected, loc := detectProbe(p, home, probe)
		srv, configured := serversByName[probe.mcp.ServerName]
		enabled := configured && srv.Enabled

		status := "not installed"
		switch {
		case configured && enabled:
			status = "active"
		case configured && !enabled:
			status = "disabled"
		case detected:
			status = "detected"
		}

		results = append(results, PluginStatus{
			ID:           probe.id,
			Name:         probe.name,
			Category:     probe.category,
			Icon:         probe.icon,
			Mono:         probe.mono,
			Description:  probe.description,
			BridgeType:   probe.bridgeType,
			HostSetup:    probe.hostSetup,
			PlatformNote: probe.platformNote,
			Detected:     detected,
			Location:     loc,
			Configured:   configured,
			Enabled:      enabled,
			Status:       status,
			MCP:          clonePluginMCP(probe.mcp),
			Skill:        clonePluginSkill(probe.skill),
			Tags:         append([]string(nil), probe.tags...),
		})
	}

	sort.SliceStable(results, func(i, j int) bool {
		return statusRank(results[i].Status) < statusRank(results[j].Status)
	})
	return results
}

func detectProbe(p platform.Adapter, home string, probe pluginProbe) (bool, string) {
	for _, bin := range probe.bins {
		if path, ok := p.LookPath(bin); ok {
			return true, path
		}
	}
	for _, app := range probe.apps {
		if appPath, ok := p.AppInstalled(app); ok {
			return true, appPath
		}
	}
	if p.OS() == "darwin" {
		for _, pat := range probe.darwinAppGlobs {
			if matches, err := filepath.Glob(pat); err == nil && len(matches) > 0 {
				return true, matches[0]
			}
		}
	}
	if home != "" {
		for _, relDir := range probe.detectDirs {
			cand := filepath.Join(home, relDir)
			if _, err := os.Stat(cand); err == nil {
				return true, cand
			}
		}
	}
	return false, ""
}

func statusRank(status string) int {
	switch status {
	case "active":
		return 0
	case "disabled":
		return 1
	case "detected":
		return 2
	default:
		return 3
	}
}

func clonePluginMCP(m PluginMCP) PluginMCP {
	out := m
	if m.Args != nil {
		out.Args = append([]string(nil), m.Args...)
	}
	if m.Env != nil {
		out.Env = make(map[string]string, len(m.Env))
		for k, v := range m.Env {
			out.Env[k] = v
		}
	}
	if m.Headers != nil {
		out.Headers = make(map[string]string, len(m.Headers))
		for k, v := range m.Headers {
			out.Headers[k] = v
		}
	}
	return out
}

func clonePluginSkill(s *PluginSkill) *PluginSkill {
	if s == nil {
		return nil
	}
	cp := *s
	return &cp
}
