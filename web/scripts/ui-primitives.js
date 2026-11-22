(function () {
  var THEME_KEY = 'ui-theme';

  function esc(s) {
    return String(s == null ? '' : s).replace(/[&<>"']/g, function (c) {
      return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
    });
  }

  function toast(msg) {
    var el = document.getElementById('toast');
    if (!el) return;
    el.textContent = msg;
    el.hidden = false;
    clearTimeout(toast._t);
    toast._t = setTimeout(function () { el.hidden = true; }, 2600);
  }

  // ---------- Sticky Header Scroll Docking ----------
  var header = document.getElementById('site-header');
  function syncDock() {
    if (!header) return;
    header.dataset.docked = window.scrollY > 12 ? 'true' : 'false';
  }
  syncDock();
  window.addEventListener('scroll', syncDock, { passive: true });

  // ---------- Theme Switcher ('system' | 'light' | 'dark') ----------
  var systemDark = window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : { matches: false };

  function themeChoice() {
    try { return localStorage.getItem(THEME_KEY) || 'system'; } catch (e) { return 'system'; }
  }

  function applyTheme() {
    var c = themeChoice();
    var dark = c === 'system' ? Boolean(systemDark.matches) : c === 'dark';
    document.documentElement.dataset.theme = dark ? 'dark' : 'light';
    document.querySelectorAll('[data-theme-choice]').forEach(function (b) {
      b.setAttribute('aria-checked', b.dataset.themeChoice === c ? 'true' : 'false');
    });
  }

  if (systemDark && typeof systemDark.addEventListener === 'function') {
    systemDark.addEventListener('change', applyTheme);
  }
  applyTheme();

  // ---------- Sidebar Navigation & Live Filter ----------
  function showPage(name) {
    var pages = document.querySelectorAll('.set-page');
    var navLinks = document.querySelectorAll('[data-nav]');
    if (!pages.length) return;
    pages.forEach(function (sec) {
      sec.hidden = sec.id !== 'page-' + name;
    });
    navLinks.forEach(function (a) {
      a.setAttribute('aria-current', a.dataset.nav === name ? 'true' : 'false');
    });
  }

  function initNav() {
    var navLinks = Array.prototype.slice.call(document.querySelectorAll('[data-nav]'));
    if (!navLinks.length) return;
    navLinks.forEach(function (a) {
      a.addEventListener('click', function (e) {
        e.preventDefault();
        var target = a.dataset.nav;
        try { history.replaceState(null, '', '#' + target); } catch (err) {}
        showPage(target);
      });
    });

    var navSearch = document.getElementById('nav-search');
    if (navSearch) {
      navSearch.addEventListener('input', function (e) {
        var q = e.target.value.trim().toLowerCase();
        navLinks.forEach(function (a) {
          a.hidden = q !== '' && !a.textContent.toLowerCase().includes(q);
        });
      });
    }

    var available = navLinks.map(function (a) { return a.dataset.nav; });
    var initial = (window.location.hash || '').slice(1);
    showPage(available.indexOf(initial) >= 0 ? initial : available[0]);
  }

  // ---------- Custom Searchable Dropdown Pickers ----------
  function closePickers(except) {
    document.querySelectorAll('.pick-menu').forEach(function (m) {
      if (m === except) return;
      m.hidden = true;
      var b = m.parentNode && m.parentNode.querySelector('.pick-btn');
      if (b) b.setAttribute('aria-expanded', 'false');
    });
  }

  function paintPicker(select) {
    var btn = select.parentNode && select.parentNode.querySelector('.pick-btn');
    if (!btn) return;
    var opt = select.options[select.selectedIndex];
    var iconSlot = btn.querySelector('.pick-btn-icon');
    var lbl = btn.querySelector('.pick-label');
    if (iconSlot) {
      var u = opt && opt.dataset.icon ? opt.dataset.icon : '';
      var cls = 'brand-icon' + (opt && opt.dataset.mono === 'true' ? ' brand-icon-mono' : '');
      iconSlot.innerHTML = u ? '<img class="' + cls + '" src="' + esc(u) + '" alt="" aria-hidden="true" />' : '';
      iconSlot.hidden = !u;
    }
    if (lbl) lbl.textContent = opt ? (opt.dataset.label || opt.textContent.trim()) : 'Choose…';
  }

  function openPicker(select) {
    var box = select.parentNode;
    var menu = box.querySelector('.pick-menu');
    menu.innerHTML = '';

    var searchable = select.options.length > 7 || select.dataset.searchable === 'true';
    var searchInput = null;
    if (searchable) {
      var wrap = document.createElement('div');
      wrap.className = 'pick-search-wrap';
      var lbl = document.createElement('label');
      lbl.className = 'pick-search';
      lbl.innerHTML = '<svg width="14" height="14" viewBox="0 0 24 24" aria-hidden="true"><circle cx="11" cy="11" r="6.5" /><path d="M16 16l4.5 4.5" /></svg>';
      searchInput = document.createElement('input');
      searchInput.type = 'search';
      searchInput.placeholder = 'Search…';
      searchInput.autocomplete = 'off';
      searchInput.setAttribute('aria-label', 'Filter options');
      lbl.appendChild(searchInput);
      wrap.appendChild(lbl);
      menu.appendChild(wrap);
    }

    var listBox = document.createElement('div');
    listBox.style.display = 'grid';
    listBox.style.gap = '2px';
    menu.appendChild(listBox);

    function renderItems(query) {
      var q = String(query || '').trim().toLowerCase();
      listBox.innerHTML = '';
      var lastGroup = '';
      var count = 0;
      Array.prototype.forEach.call(select.options, function (o) {
        var labelText = o.dataset.label || o.textContent.trim();
        var descText = o.dataset.desc || '';
        if (q && !labelText.toLowerCase().includes(q) && !descText.toLowerCase().includes(q) && !o.value.toLowerCase().includes(q)) {
          return;
        }
        count++;
        if (o.dataset.group && o.dataset.group !== lastGroup) {
          if (lastGroup !== '') {
            var hr = document.createElement('div');
            hr.className = 'pick-divider';
            listBox.appendChild(hr);
          }
          var gl = document.createElement('div');
          gl.className = 'pick-group-label';
          gl.textContent = o.dataset.group;
          listBox.appendChild(gl);
          lastGroup = o.dataset.group;
        }
        var item = document.createElement('button');
        item.type = 'button';
        item.className = 'pick-item';
        item.setAttribute('role', 'option');
        item.setAttribute('aria-selected', o.selected ? 'true' : 'false');
        item.dataset.value = o.value;
        if (o.dataset.dim === 'true') item.dataset.dim = 'true';

        if (o.dataset.icon) {
          var img = document.createElement('img');
          img.className = 'brand-icon' + (o.dataset.mono === 'true' ? ' brand-icon-mono' : '');
          img.src = o.dataset.icon;
          img.alt = '';
          img.setAttribute('aria-hidden', 'true');
          item.appendChild(img);
        } else if (o.dataset.ready !== undefined) {
          var mark = document.createElement('span');
          mark.className = 'mark';
          mark.dataset.ready = o.dataset.ready;
          item.appendChild(mark);
        }

        var text = document.createElement('span');
        text.className = 'pick-text';
        var name = document.createElement('strong');
        name.textContent = labelText;
        text.appendChild(name);
        if (descText) {
          var desc = document.createElement('span');
          desc.textContent = descText;
          text.appendChild(desc);
        }
        item.appendChild(text);

        var check = document.createElement('span');
        check.className = 'pick-check';
        check.textContent = o.selected ? '✓' : '';
        item.appendChild(check);
        listBox.appendChild(item);
      });
      if (count === 0) {
        var empty = document.createElement('div');
        empty.className = 'pick-empty';
        empty.textContent = 'No matches';
        listBox.appendChild(empty);
      }
    }

    renderItems('');

    if (searchInput) {
      searchInput.addEventListener('input', function () {
        renderItems(searchInput.value);
      });
      searchInput.addEventListener('keydown', function (e) {
        if (e.key === 'ArrowDown') {
          e.preventDefault();
          var first = listBox.querySelector('.pick-item');
          if (first) first.focus();
        } else if (e.key === 'Enter') {
          e.preventDefault();
          var firstMatch = listBox.querySelector('.pick-item');
          if (firstMatch) firstMatch.click();
        }
      });
    }

    var r = box.getBoundingClientRect();
    menu.dataset.dir = r.bottom + 280 > window.innerHeight && r.top > 280 ? 'up' : 'down';
    closePickers(menu);
    menu.hidden = false;
    box.querySelector('.pick-btn').setAttribute('aria-expanded', 'true');
    if (searchInput) {
      searchInput.focus();
    } else {
      var current = listBox.querySelector('[aria-selected="true"]') || listBox.querySelector('.pick-item');
      if (current) current.focus();
    }
  }

  function enhancePickers() {
    document.querySelectorAll('select[data-pretty]').forEach(function (select) {
      if (!select.dataset.enhanced) {
        select.dataset.enhanced = 'true';
        select.classList.add('pick-native');
        select.tabIndex = -1;
        var btn = document.createElement('button');
        btn.type = 'button';
        btn.className = 'pick-btn';
        btn.setAttribute('aria-haspopup', 'listbox');
        btn.setAttribute('aria-expanded', 'false');
        btn.setAttribute('aria-label', select.getAttribute('aria-label') || 'Choose');
        var iconSlot = document.createElement('span');
        iconSlot.className = 'pick-btn-icon';
        iconSlot.hidden = true;
        btn.appendChild(iconSlot);
        var label = document.createElement('span');
        label.className = 'pick-label';
        btn.appendChild(label);
        select.insertAdjacentElement('afterend', btn);
        var menu = document.createElement('div');
        menu.className = 'pick-menu';
        menu.setAttribute('role', 'listbox');
        menu.hidden = true;
        select.parentNode.appendChild(menu);
        select.parentNode.classList.add('pick');
        select.addEventListener('change', function () { paintPicker(select); });
      }
      paintPicker(select);
    });
  }

  // ---------- Steppers, Switches, Segmented Radios & Clipboard ----------
  function syncStepperButtons(stepper) {
    var out = stepper.querySelector('output');
    var btns = stepper.querySelectorAll('button');
    if (!out || btns.length < 2) return;
    var val = parseFloat(out.textContent);
    var min = stepper.dataset.min !== undefined ? parseFloat(stepper.dataset.min) : -Infinity;
    var max = stepper.dataset.max !== undefined ? parseFloat(stepper.dataset.max) : Infinity;
    btns[0].disabled = !isNaN(val) && val <= min;
    btns[btns.length - 1].disabled = !isNaN(val) && val >= max;
  }

  function copyText(text, label) {
    if (navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(text).then(function () {
        toast(label || 'Copied to clipboard');
      }).catch(function () {
        fallbackCopy(text, label);
      });
      return;
    }
    fallbackCopy(text, label);
  }

  function fallbackCopy(text, label) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try {
      document.execCommand('copy');
      toast(label || 'Copied to clipboard');
    } catch (e) {
      toast('Copy failed');
    }
    document.body.removeChild(ta);
  }

  document.addEventListener('click', function (e) {
    // 1. Custom picker toggle & option selection
    var pickBtn = e.target.closest('.pick-btn');
    if (pickBtn) {
      var menu = pickBtn.parentNode.querySelector('.pick-menu');
      if (menu.hidden) openPicker(pickBtn.parentNode.querySelector('select[data-pretty]'));
      else closePickers(null);
      return;
    }
    var pickItem = e.target.closest('.pick-item');
    if (pickItem) {
      var pick = pickItem.closest('.pick');
      var select = pick.querySelector('select[data-pretty]');
      var changed = select.value !== pickItem.dataset.value;
      select.value = pickItem.dataset.value;
      paintPicker(select);
      closePickers(null);
      pick.querySelector('.pick-btn').focus();
      if (changed) select.dispatchEvent(new Event('change', { bubbles: true }));
      return;
    }
    if (!e.target.closest('.pick')) closePickers(null);

    // 2. Theme choice buttons
    var themeBtn = e.target.closest('[data-theme-choice]');
    if (themeBtn) {
      try {
        if (themeBtn.dataset.themeChoice === 'system') localStorage.removeItem(THEME_KEY);
        else localStorage.setItem(THEME_KEY, themeBtn.dataset.themeChoice);
      } catch (err) {}
      applyTheme();
      return;
    }

    // 3. Generic segmented radio buttons
    var radioBtn = e.target.closest('.segmented[role="radiogroup"] button[role="radio"]');
    if (radioBtn) {
      var group = radioBtn.closest('.segmented');
      group.querySelectorAll('button[role="radio"]').forEach(function (b) {
        b.setAttribute('aria-checked', b === radioBtn ? 'true' : 'false');
      });
      radioBtn.dispatchEvent(new CustomEvent('change', { bubbles: true, detail: { value: radioBtn.dataset.value || radioBtn.textContent.trim() } }));
      return;
    }

    // 4. Pill switches
    var sw = e.target.closest('.switch[role="switch"]');
    if (sw && !sw.disabled) {
      var next = sw.getAttribute('aria-checked') !== 'true';
      sw.setAttribute('aria-checked', next ? 'true' : 'false');
      sw.dispatchEvent(new CustomEvent('change', { bubbles: true, detail: { checked: next } }));
      return;
    }

    // 5. Numeric steppers
    var stepBtn = e.target.closest('.stepper button');
    if (stepBtn && !stepBtn.disabled) {
      var stepper = stepBtn.closest('.stepper');
      var out = stepper.querySelector('output');
      var btns = Array.prototype.slice.call(stepper.querySelectorAll('button'));
      if (out && btns.length >= 2) {
        var cur = parseFloat(out.textContent) || 0;
        var step = parseFloat(stepper.dataset.step) || 1;
        var min = stepper.dataset.min !== undefined ? parseFloat(stepper.dataset.min) : -Infinity;
        var max = stepper.dataset.max !== undefined ? parseFloat(stepper.dataset.max) : Infinity;
        var isDec = stepBtn.dataset.stepDir === 'down' || (stepBtn.dataset.stepDir !== 'up' && stepBtn === btns[0]);
        var val = Math.min(max, Math.max(min, cur + (isDec ? -step : step)));
        out.textContent = String(val);
        syncStepperButtons(stepper);
        stepper.dispatchEvent(new CustomEvent('change', { bubbles: true, detail: { value: val } }));
      }
      return;
    }

    // 6. Declarative copy triggers
    var copyBtn = e.target.closest('[data-copy-target], [data-copy-text]');
    if (copyBtn) {
      var label = copyBtn.dataset.copyToast || 'Copied to clipboard';
      if (copyBtn.dataset.copyTarget) {
        var targetEl = document.querySelector(copyBtn.dataset.copyTarget);
        if (targetEl) copyText(targetEl.textContent, label);
      } else {
        copyText(copyBtn.dataset.copyText, label);
      }
      return;
    }
  });

  document.addEventListener('keydown', function (e) {
    if (e.key === 'Escape') { closePickers(null); return; }
    var item = document.activeElement && document.activeElement.closest && document.activeElement.closest('.pick-item');
    if (!item) return;
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault();
      var items = Array.prototype.slice.call(item.parentNode.querySelectorAll('.pick-item'));
      var idx = items.indexOf(item);
      var next = items[(idx + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length];
      if (next) next.focus();
    }
  });

  initNav();
  enhancePickers();
  document.querySelectorAll('.stepper').forEach(syncStepperButtons);

  window.UIDesign = {
    toast: toast,
    applyTheme: applyTheme,
    enhancePickers: enhancePickers,
    showPage: showPage
  };
})();
