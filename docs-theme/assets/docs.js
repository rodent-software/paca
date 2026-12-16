/* The docs have three pieces of behaviour: a small-screen navigation drawer,
   the search palette, and Mermaid diagrams. All are progressive: without this
   script the links and page content still work, and the search button simply
   does nothing. */
(() => {
  const body = document.body;

  /* ---------- navigation drawer ---------- */

  const navToggle = document.querySelector('[data-nav-toggle]');
  const setNav = (open) => {
    body.classList.toggle('nav-open', open);
    if (navToggle) navToggle.setAttribute('aria-expanded', String(open));
  };

  if (navToggle) {
    navToggle.addEventListener('click', () => {
      setNav(!body.classList.contains('nav-open'));
    });
  }
  document.querySelectorAll('[data-nav-close]').forEach((element) => {
    element.addEventListener('click', () => setNav(false));
  });
  document.querySelectorAll('.sidebar a').forEach((link) => {
    link.addEventListener('click', () => setNav(false));
  });

  /* ---------- copy buttons ---------- */

  document.querySelectorAll('.content .codehilite').forEach((block) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'copy-code';
    button.textContent = 'Copy';
    button.setAttribute('aria-label', 'Copy code');
    button.addEventListener('click', async () => {
      const code = block.querySelector('code');
      if (!code) return;
      try {
        await navigator.clipboard.writeText(code.textContent);
        button.textContent = 'Copied';
      } catch (err) {
        button.textContent = 'Copy failed';
      }
      window.setTimeout(() => { button.textContent = 'Copy'; }, 1400);
    });
    block.append(button);
  });

  /* ---------- mermaid diagrams ---------- */

  /* Loaded only on pages with `mermaid: true` in their front matter. Mermaid
     renders from the .mermaid elements after the DOM is parsed. */
  const renderMermaid = () => {
    if (!window.mermaid || !document.querySelector('.mermaid')) return;
    document.querySelectorAll('.mermaid[data-source]').forEach((element) => {
      element.textContent = element.dataset.source;
    });
    window.mermaid.initialize({
      startOnLoad: false,
      securityLevel: 'strict',
      theme: 'base',
      fontFamily: 'Lexend, ui-sans-serif, system-ui, sans-serif',
      themeVariables: {
        background: '#2d353b',
        primaryColor: '#343f44',
        primaryTextColor: '#d3c6aa',
        primaryBorderColor: '#4f585e',
        secondaryColor: '#3d484d',
        tertiaryColor: '#3d484d',
        lineColor: '#9da9a0',
        textColor: '#d3c6aa',
        mainBkg: '#343f44',
        nodeBorder: '#4f585e',
        clusterBkg: '#2d353b',
        clusterBorder: '#4f585e',
        edgeLabelBackground: '#2d353b',
        fontSize: '16px',
      },
    });
    window.mermaid.run({ querySelector: '.mermaid' });
  };

  if (document.readyState === 'loading') {
    document.addEventListener('DOMContentLoaded', renderMermaid);
  } else {
    renderMermaid();
  }

  /* ---------- search palette ---------- */

  const dialog = document.getElementById('search-palette');
  const input = document.getElementById('search-query');
  const results = document.getElementById('search-results');
  const openers = document.querySelectorAll('[data-search-open]');
  if (!dialog || !input || !results) return;

  const root = new URL(window.DOCS_BASE_URL || './', window.location.href);
  const rootUrl = (path) => new URL(path, root).href;
  const empty = (message) => {
    results.replaceChildren();
    const p = document.createElement('p');
    p.className = 'palette-empty';
    p.textContent = message;
    results.append(p);
  };

  let worker = null;
  let ready = false;
  let minLength = 2;
  let selected = -1;
  let timer = 0;
  let returnFocus = null;

  const select = (index) => {
    const rows = results.querySelectorAll('.palette-row');
    if (!rows.length) return;
    selected = (index + rows.length) % rows.length;
    rows.forEach((row, i) => {
      const on = i === selected;
      row.classList.toggle('is-selected', on);
      row.setAttribute('aria-selected', String(on));
    });
    rows[selected].scrollIntoView({ block: 'nearest' });
  };

  const render = (items) => {
    results.replaceChildren();
    selected = -1;
    if (!items.length) {
      empty('No results found.');
      return;
    }
    items.forEach((item) => {
      const row = document.createElement('a');
      row.className = 'palette-row';
      row.href = rootUrl(item.location);
      row.setAttribute('role', 'option');

      const title = document.createElement('span');
      title.className = 'palette-row-title';
      title.textContent = item.title || item.location;

      const where = document.createElement('span');
      where.className = 'palette-row-where';
      where.textContent = item.summary || item.location;

      row.append(title, where);
      row.addEventListener('mouseenter', () => {
        const rows = [...results.querySelectorAll('.palette-row')];
        select(rows.indexOf(row));
      });
      results.append(row);
    });
  };

  const search = () => {
    const query = input.value.trim();
    if (!query) {
      empty('Type to search the documentation.');
      return;
    }
    if (!ready) {
      empty('Search is still loading…');
      return;
    }
    if (query.length < minLength) {
      empty(`Type at least ${minLength} characters.`);
      return;
    }
    worker.postMessage({ query });
  };

  const openSearch = () => {
    if (dialog.open) return;
    returnFocus = document.activeElement;
    if (typeof dialog.showModal === 'function') {
      dialog.showModal();
    } else {
      dialog.setAttribute('open', '');
    }
    input.focus();
    input.select();
    search();
  };

  const closeSearch = () => {
    if (typeof dialog.close === 'function') {
      dialog.close();
    } else {
      dialog.removeAttribute('open');
    }
    if (returnFocus && typeof returnFocus.focus === 'function') returnFocus.focus();
  };

  openers.forEach((button) => button.addEventListener('click', openSearch));
  document.querySelectorAll('[data-search-close]').forEach((button) => {
    button.addEventListener('click', closeSearch);
  });

  // A click on the dialog itself is a click on the backdrop; clicks on the form
  // and result rows have a deeper target.
  dialog.addEventListener('click', (event) => {
    if (event.target === dialog) closeSearch();
  });

  input.addEventListener('input', () => {
    window.clearTimeout(timer);
    timer = window.setTimeout(search, 140);
  });

  const form = dialog.querySelector('[data-search-form]');
  if (form) {
    form.addEventListener('submit', (event) => {
      event.preventDefault();
      const selectedRow = results.querySelector('.palette-row.is-selected');
      if (selectedRow) {
        window.location.href = selectedRow.href;
      } else {
        search();
      }
    });
  }

  input.addEventListener('keydown', (event) => {
    if (event.key === 'ArrowDown') {
      event.preventDefault();
      select(selected + 1);
    } else if (event.key === 'ArrowUp') {
      event.preventDefault();
      select(selected - 1);
    } else if (event.key === 'Enter' && selected >= 0) {
      event.preventDefault();
      const selectedRow = results.querySelectorAll('.palette-row')[selected];
      if (selectedRow) window.location.href = selectedRow.href;
    }
  });

  document.addEventListener('keydown', (event) => {
    const target = event.target;
    const tag = (target && target.tagName ? target.tagName : '').toLowerCase();
    const typing = tag === 'input' || tag === 'textarea' || tag === 'select' || (target && target.isContentEditable);
    const slash = event.key === '/' && !typing && !event.metaKey && !event.ctrlKey && !event.altKey;
    const commandK = (event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 'k';
    if (slash || commandK) {
      event.preventDefault();
      openSearch();
      return;
    }
    if (event.key === 'Escape' && body.classList.contains('nav-open')) {
      setNav(false);
    }
  });

  if (!window.Worker) {
    empty('Search needs a browser with Web Workers.');
    return;
  }

  try {
    worker = new Worker(rootUrl('search/worker.js'));
  } catch (err) {
    empty('Search is unavailable in this browser.');
    return;
  }
  worker.addEventListener('message', (event) => {
    const data = event.data;
    if (data.config) minLength = data.config.min_search_length || minLength;
    if (data.allowSearch) {
      ready = true;
      if (dialog.open) search();
    }
    if (data.results) render(data.results);
  });
  worker.postMessage({ init: true });
})();
