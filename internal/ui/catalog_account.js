// Only inspect account controls. Search results, form values, cookies and
// personal information are never used as evidence of a signed-in session.
(() => {
  const shown = el => el.getClientRects().length && getComputedStyle(el).visibility !== 'hidden' &&
    getComputedStyle(el).opacity !== '0';
  const present = query => [...document.querySelectorAll(query)].some(shown);
  if (present('input[type=password],#loginForm,.login-form') ||
      /^\/(?:login|signin|sign-in)(?:[./]|$)/i.test(location.pathname)) return 'guest';
  const inHeader = 'header,nav,#header,.header,.user-menu,.userMenu,.user-profile,.profile-menu,#userWidget,#profileMenu,.profileMenu,.account-menu,[role="navigation"],[role="menu"]';
  const actions = document.querySelectorAll('a[href],form[action],button[data-action],button[name]');
  let session = '';
  let signOutControl = false;
  for (const el of actions) {
    if (el.closest('z-bookcard,#searchResultBox,.book-description,#bookDescriptionBox,article,template')) continue;
    const action = el.getAttribute('data-action') || el.getAttribute('name');
    const link = el.getAttribute('href') || el.getAttribute('action') || '';
    let path = '';
    if (link) {
      try {
        const u = new URL(link,location.href);
        if (u.origin === location.origin) path = u.pathname;
      } catch { continue; }
    }
    const menu = !!el.closest(inHeader);
    const exit = /^\/(?:users?\/|account\/|profile\/|auth\/)?(?:log[-_]?out|sign[-_]?out)(?:[./]|$)/i.test(path) ||
      /^(?:logout|signout)$/i.test(action) || (menu && /^(?:log out|sign out|退出登录|登出|注销|登出帳號)$/i.test(el.textContent.trim()));
    if (exit) {
      if (shown(el)) return 'in';
      // Account dropdowns usually hide logout until the menu is opened.
      signOutControl = true;
    }
    const signIn = /^\/(?:users?\/|account\/|auth\/)?(?:login|sign[-_]?in)(?:[./]|$)/i.test(path) ||
      /^(?:login|signin)$/i.test(action) || (menu && /^(?:log in|sign in|登录|登入|登錄)$/i.test(el.textContent.trim()));
    if (signIn && shown(el)) session = 'guest';
  }
  if (session) return session;
  if (signOutControl) return 'in';
  if (present('header [data-authenticated="true"],.header [data-authenticated="true"],header a[href^="/profile"] img,.header a[href^="/profile"] img,header .user-menu .user-avatar,.header .user-menu .user-avatar')) return 'in';
  return '';
})()
