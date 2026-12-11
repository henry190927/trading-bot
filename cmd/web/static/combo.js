// Searchable select and suggestion input (UI survey 2026-12, phase 2).
//
// Two progressive enhancements, desktop only (phones keep the iOS wheel and
// the native suggestion bar, same gate as the base-select CSS):
//
//   <select data-combo>  → a trigger button + popover with a search box and
//                          a grouped listbox. The <select> stays in the form,
//                          visually hidden, as the value holder: forms submit
//                          it, `required` still validates, and page code that
//                          reads .value or listens for 'change' is untouched.
//                          Code that sets .value, or rebuilds the options, is
//                          picked up too (setter wrap + MutationObserver).
//   <input data-combo list=…> → the browser's <datalist> dropdown (drawn by
//                          the OS, unstyleable) replaced by the same listbox
//                          under the field; the input stays free text.
//
// Optional attributes on the select:
//   data-combo-search  placeholder of the search box
//   data-combo-empty   text when nothing matches
//   data-combo-main    group label for plain options
//   data-combo-offlist group label for options marked data-offlist
//   data-combo-more    label of a last row that opens ⌘K in add mode
// <optgroup> labels are used as group labels when present.
(function () {
  'use strict';
  if (!window.matchMedia || !matchMedia('(any-pointer: fine), (min-width: 1024px)').matches) return;
  var popoverOK = typeof HTMLElement !== 'undefined' && HTMLElement.prototype.hasOwnProperty('popover');
  if (!popoverOK) return;

  var uid = 0;
  var CHEVRON = '<svg class="combo-chev" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="m6 9 6 6 6-6"/></svg>';
  var CHECK = '<svg class="combo-check" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M20 6 9 17l-5-5"/></svg>';

  function lc(s) { return String(s || '').toLowerCase(); }

  // Prefix matches first, then substring; the original order otherwise.
  function rank(items, q) {
    q = lc(q).trim();
    if (!q) return items.slice();
    var pre = [], sub = [];
    items.forEach(function (it) {
      var hay = lc(it.text + ' ' + it.value + ' ' + (it.hint || ''));
      if (lc(it.text).indexOf(q) === 0 || lc(it.value).indexOf(q) === 0) pre.push(it);
      else if (hay.indexOf(q) >= 0) sub.push(it);
    });
    return pre.concat(sub);
  }

  // Popover placed under (or, when there is no room, over) its anchor. The
  // popover sits in the top layer, so no overflow:auto toolbar clips it.
  function place(pop, anchor) {
    var r = anchor.getBoundingClientRect();
    pop.style.minWidth = Math.max(r.width, 180) + 'px';
    var h = pop.offsetHeight, w = pop.offsetWidth;
    var below = innerHeight - r.bottom - 8, above = r.top - 8;
    var top = (h > below && above > below) ? Math.max(8, r.top - 4 - h) : r.bottom + 4;
    var left = Math.max(8, Math.min(r.left, innerWidth - w - 8));
    pop.style.top = top + 'px';
    pop.style.left = left + 'px';
  }

  // One listbox renderer for both modes.
  function makeList(owner) {
    var ul = document.createElement('ul');
    ul.className = 'combo-list';
    ul.id = 'combo-list-' + (++uid);
    ul.setAttribute('role', 'listbox');
    var rows = [], items = [], active = -1;
    function setActive(i, scroll) {
      if (!rows.length) { active = -1; owner.onActive(null); return; }
      active = Math.max(0, Math.min(i, rows.length - 1));
      rows.forEach(function (li, j) { li.classList.toggle('active', j === active); });
      owner.onActive(rows[active]);
      if (scroll !== false) rows[active].scrollIntoView({ block: 'nearest' });
    }
    function render(list, selected, empty) {
      ul.innerHTML = ''; rows = []; items = list;
      if (!list.length) {
        var e = document.createElement('li');
        e.className = 'combo-empty'; e.textContent = empty || '—';
        ul.appendChild(e);
        active = -1; owner.onActive(null);
        return;
      }
      var g = null, groups = list.some(function (it) { return it.group; });
      list.forEach(function (it, i) {
        if (groups && it.group !== g) {
          g = it.group;
          var gh = document.createElement('li');
          gh.className = 'combo-group'; gh.setAttribute('role', 'presentation');
          gh.textContent = g || '';
          ul.appendChild(gh);
        }
        var li = document.createElement('li');
        li.id = ul.id + '-' + i;
        li.className = 'combo-opt' + (it.action ? ' combo-action' : '');
        li.setAttribute('role', 'option');
        var on = !it.action && it.value === selected;
        li.setAttribute('aria-selected', on ? 'true' : 'false');
        var t = document.createElement('span'); t.className = 'combo-t'; t.textContent = it.text; li.appendChild(t);
        if (it.hint) { var h = document.createElement('span'); h.className = 'combo-h'; h.textContent = it.hint; li.appendChild(h); }
        if (on) li.insertAdjacentHTML('beforeend', CHECK);
        // mousedown, not click: the search box must not lose focus first.
        li.addEventListener('mousedown', function (ev) { ev.preventDefault(); owner.pick(it); });
        li.addEventListener('mousemove', function () { if (active !== i) setActive(i, false); });
        ul.appendChild(li); rows.push(li);
      });
      var start = 0;
      for (var k = 0; k < list.length; k++) if (!list[k].action && list[k].value === selected) { start = k; break; }
      setActive(start);
    }
    function key(ev) {
      if (ev.key === 'ArrowDown') { ev.preventDefault(); setActive(active + 1); return true; }
      if (ev.key === 'ArrowUp') { ev.preventDefault(); setActive(active - 1); return true; }
      if (ev.key === 'PageDown') { ev.preventDefault(); setActive(active + 8); return true; }
      if (ev.key === 'PageUp') { ev.preventDefault(); setActive(active - 8); return true; }
      if (ev.key === 'Enter' && active >= 0 && items[active]) { ev.preventDefault(); owner.pick(items[active]); return true; }
      return false;
    }
    return { el: ul, render: render, key: key, setActive: setActive };
  }

  // ---------------------------------------------------------------- select
  function enhanceSelect(sel) {
    if (sel.dataset.comboReady) return;
    sel.dataset.comboReady = '1';
    var d = sel.dataset;

    var wrap = document.createElement('span');
    wrap.className = 'combo';
    sel.parentNode.insertBefore(wrap, sel);
    wrap.appendChild(sel);
    sel.classList.add('combo-native');
    sel.tabIndex = -1;

    var trig = document.createElement('button');
    trig.type = 'button';
    trig.className = 'combo-trigger';
    trig.setAttribute('aria-haspopup', 'listbox');
    trig.setAttribute('aria-expanded', 'false');
    var lab = sel.id && document.querySelector('label[for="' + sel.id + '"]');
    if (lab) {
      // The label now names the trigger; clicking it opens the list.
      if (!lab.id) lab.id = 'combo-lab-' + (++uid);
      trig.setAttribute('aria-labelledby', lab.id);
      lab.addEventListener('click', function (ev) { ev.preventDefault(); trig.focus(); });
    } else if (sel.getAttribute('aria-label')) {
      trig.setAttribute('aria-label', sel.getAttribute('aria-label'));
    }
    trig.innerHTML = '<span class="combo-val"></span>' + CHEVRON;
    var valEl = trig.firstChild;
    wrap.appendChild(trig);

    var pop = document.createElement('div');
    pop.className = 'combo-pop';
    pop.setAttribute('popover', 'auto');
    var search = document.createElement('input');
    search.type = 'text';
    search.className = 'combo-search';
    search.setAttribute('role', 'combobox');
    search.setAttribute('aria-autocomplete', 'list');
    search.setAttribute('aria-expanded', 'true');
    search.autocomplete = 'off'; search.spellcheck = false;
    search.placeholder = d.comboSearch || '';
    var head = document.createElement('div');
    head.className = 'combo-head';
    head.innerHTML = '<svg class="combo-mag" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" aria-hidden="true"><circle cx="11" cy="11" r="7"/><path d="m20 20-3.5-3.5"/></svg>';
    head.appendChild(search);
    pop.appendChild(head);
    // Off the trigger's wrapper: a popover is top-layer anyway, and inside a
    // <label> or <form> it would inherit their click and submit behaviour.
    document.body.appendChild(pop);

    var owner = {
      onActive: function (li) {
        if (li) search.setAttribute('aria-activedescendant', li.id);
        else search.removeAttribute('aria-activedescendant');
      },
      pick: function (it) {
        pop.hidePopover();
        if (it.action === 'cmdk-add') { if (window.cmdkOpen) window.cmdkOpen('add'); return; }
        if (sel.value !== it.value) {
          sel.value = it.value;
          sel.dispatchEvent(new Event('input', { bubbles: true }));
          sel.dispatchEvent(new Event('change', { bubbles: true }));
        }
        trig.focus();
      }
    };
    var list = makeList(owner);
    search.setAttribute('aria-controls', list.el.id);
    pop.appendChild(list.el);

    function items() {
      var out = [];
      Array.prototype.forEach.call(sel.options, function (o) {
        if (o.value === '' || o.disabled || o.hidden) return;
        var grp = o.parentNode && o.parentNode.tagName === 'OPTGROUP' ? o.parentNode.label
          : (o.dataset.offlist ? (d.comboOfflist || '') : (d.comboMain || ''));
        out.push({ value: o.value, text: o.textContent.trim(), hint: o.dataset.hint || '', group: grp });
      });
      return out;
    }
    function refresh() {
      var shown = rank(items(), search.value);
      // The ⌘K row joins the last group, so it adds no header of its own.
      if (d.comboMore) shown.push({ action: 'cmdk-add', text: d.comboMore, value: '', group: shown.length ? shown[shown.length - 1].group : '' });
      list.render(shown, sel.value, d.comboEmpty);
    }
    function paint() {
      var o = sel.options[sel.selectedIndex];
      var empty = !o || o.value === '';
      valEl.textContent = o ? o.textContent.trim() : '';
      trig.classList.toggle('is-placeholder', empty);
      trig.disabled = sel.disabled;
    }
    function open(initial) {
      if (sel.disabled) return;
      search.value = initial || '';
      pop.showPopover();
      refresh();
      place(pop, trig);
      search.focus();
      if (initial) search.setSelectionRange(initial.length, initial.length);
    }

    trig.addEventListener('click', function () { if (!pop.matches(':popover-open')) open(); });
    trig.addEventListener('keydown', function (ev) {
      if (ev.key === 'ArrowDown' || ev.key === 'ArrowUp' || ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); open(); return; }
      // Type-to-search straight from the closed control.
      if (ev.key.length === 1 && !ev.metaKey && !ev.ctrlKey && !ev.altKey) { ev.preventDefault(); open(ev.key); }
    });
    search.addEventListener('input', refresh);
    search.addEventListener('keydown', function (ev) {
      if (list.key(ev)) return;
      if (ev.key === 'Escape') { ev.preventDefault(); pop.hidePopover(); trig.focus(); }
      else if (ev.key === 'Tab') { pop.hidePopover(); }
    });
    pop.addEventListener('toggle', function (ev) {
      var on = ev.newState === 'open';
      trig.setAttribute('aria-expanded', on ? 'true' : 'false');
      wrap.classList.toggle('is-open', on);
    });
    // Fixed in the top layer: a page scroll would leave it floating.
    window.addEventListener('scroll', function (ev) {
      if (pop.matches(':popover-open') && !pop.contains(ev.target)) pop.hidePopover();
    }, true);
    window.addEventListener('resize', function () { if (pop.matches(':popover-open')) place(pop, trig); });

    // Keep the trigger honest when page code changes the select directly.
    var desc = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'value');
    var descIdx = Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, 'selectedIndex');
    Object.defineProperty(sel, 'value', {
      configurable: true,
      get: function () { return desc.get.call(this); },
      set: function (v) { desc.set.call(this, v); paint(); }
    });
    Object.defineProperty(sel, 'selectedIndex', {
      configurable: true,
      get: function () { return descIdx.get.call(this); },
      set: function (v) { descIdx.set.call(this, v); paint(); }
    });
    sel.addEventListener('change', paint);
    new MutationObserver(paint).observe(sel, { childList: true, subtree: true, attributes: true, attributeFilter: ['disabled', 'selected'] });
    var form = sel.form;
    if (form) form.addEventListener('reset', function () { setTimeout(paint, 0); });
    sel.addEventListener('invalid', function () { trig.classList.add('is-invalid'); });
    sel.addEventListener('change', function () { trig.classList.remove('is-invalid'); });
    paint();
  }

  // ---------------------------------------------------------------- input
  function enhanceInput(inp) {
    if (inp.dataset.comboReady) return;
    var dl = inp.list || document.getElementById(inp.getAttribute('list'));
    if (!dl) return;
    inp.dataset.comboReady = '1';
    var values = Array.prototype.map.call(dl.options, function (o) {
      return { value: o.value, text: o.value, hint: o.label && o.label !== o.value ? o.label : '' };
    });
    inp.removeAttribute('list'); // the OS dropdown goes; the values stay here
    inp.setAttribute('role', 'combobox');
    inp.setAttribute('aria-autocomplete', 'list');
    inp.setAttribute('aria-expanded', 'false');

    var pop = document.createElement('div');
    pop.className = 'combo-pop combo-pop--suggest';
    pop.setAttribute('popover', 'manual');
    document.body.appendChild(pop);
    var owner = {
      onActive: function (li) {
        if (li) inp.setAttribute('aria-activedescendant', li.id);
        else inp.removeAttribute('aria-activedescendant');
      },
      pick: function (it) {
        inp.value = it.value;
        inp.dispatchEvent(new Event('input', { bubbles: true }));
        inp.dispatchEvent(new Event('change', { bubbles: true }));
        close();
      }
    };
    var list = makeList(owner);
    inp.setAttribute('aria-controls', list.el.id);
    pop.appendChild(list.el);

    function isOpen() { return pop.matches(':popover-open'); }
    function open() {
      // Typed text that is already a full suggestion shows everything: the
      // user came back to change it, not to narrow it.
      var q = inp.value;
      if (values.some(function (v) { return v.value === q; })) q = '';
      var shown = rank(values, q);
      if (!shown.length) { close(); return; }
      if (!isOpen()) pop.showPopover();
      inp.setAttribute('aria-expanded', 'true');
      list.render(shown, inp.value);
      if (!values.some(function (v) { return v.value === inp.value; })) list.setActive(-1, false);
      place(pop, inp);
    }
    function close() {
      if (isOpen()) pop.hidePopover();
      inp.setAttribute('aria-expanded', 'false');
    }
    inp.addEventListener('focus', open);
    inp.addEventListener('click', function () { if (!isOpen()) open(); });
    inp.addEventListener('input', open);
    inp.addEventListener('blur', close);
    inp.addEventListener('keydown', function (ev) {
      if (!isOpen()) { if (ev.key === 'ArrowDown') { ev.preventDefault(); open(); } return; }
      if (ev.key === 'Escape') { ev.preventDefault(); close(); return; }
      list.key(ev);
    });
    window.addEventListener('scroll', function (ev) { if (isOpen() && !pop.contains(ev.target)) place(pop, inp); }, true);
    window.addEventListener('resize', function () { if (isOpen()) place(pop, inp); });
  }

  function init() {
    document.querySelectorAll('select[data-combo]').forEach(enhanceSelect);
    document.querySelectorAll('input[data-combo][list]').forEach(enhanceInput);
  }
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', init);
  else init();
})();
