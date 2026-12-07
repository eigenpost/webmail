// A file, not inline in index.html, because the page's CSP allows only scripts from Eigenpost
// (docs/api/pages-and-branding.md#page-security-policy). Keep the keys in sync with LOCAL_KEY and LEGACY_THEME_KEY in
// src/lib/preferences.ts. Runs before paint so theme, density, text size, contrast
// and motion never flash. The copy's pending change wins over its prefs (null =
// removed); the old key is read only until the app moves it into the copy.
(function () {
  var pending = {};
  var prefs = {};
  var legacyTheme = null;
  try {
    // Stored names, kept from before the rename.
    var copy = JSON.parse(localStorage.getItem('imapio-preferences') || 'null');
    if (copy && typeof copy === 'object') {
      if (copy.pending && typeof copy.pending === 'object') pending = copy.pending;
      if (copy.prefs && typeof copy.prefs === 'object') prefs = copy.prefs;
    }
    legacyTheme = localStorage.getItem('imapio-theme');
  } catch {
    pending = {}; // storage blocked or the copy unreadable: the defaults
    prefs = {};
    legacyTheme = null;
  }
  function pick(field) {
    if (field in pending) return pending[field];
    if (field in prefs) return prefs[field];
    return null;
  }
  var theme = 'theme' in pending || 'theme' in prefs ? pick('theme') : legacyTheme;
  var textSize = pick('textSize');
  var root = document.documentElement;
  var dark = theme === 'dark' || (theme !== 'light' && matchMedia('(prefers-color-scheme: dark)').matches);
  root.classList.toggle('dark', dark);
  root.setAttribute('data-density', pick('density') === 'compact' ? 'compact' : 'comfortable');
  root.setAttribute('data-text-size', textSize === 'small' || textSize === 'large' ? textSize : 'default');
  root.setAttribute('data-contrast', pick('contrast') === 'high' ? 'high' : 'standard');
  root.setAttribute('data-motion', pick('reduceMotion') === 'always' ? 'always' : 'system');
})();
