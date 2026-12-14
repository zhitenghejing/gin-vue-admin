(() => {
    const storageKey = 'nightingale.login.theme';
    const system = matchMedia('(prefers-color-scheme: dark)');
    let mode = 'auto';
    try {
        const saved = localStorage.getItem(storageKey);
        if (['light', 'dark', 'auto'].includes(saved)) mode = saved;
    } catch {
        // Storage can be unavailable in a private browsing context.
    }

    function applyTheme() {
        const dark = mode === 'auto' ? system.matches : mode === 'dark';
        document.documentElement.classList.toggle('pf-v5-theme-dark', dark);
        document.querySelectorAll('.gva-theme-mode-item').forEach(button => {
            button.setAttribute('aria-pressed', String(button.value === mode));
        });
    }

    applyTheme();
    system.addEventListener('change', applyTheme);

    document.addEventListener('DOMContentLoaded', () => {
        const theme = document.getElementById('gva-login-theme');
        if (theme) {
            document.getElementById('kc-header')?.append(theme.content);
            document.querySelectorAll('.gva-theme-mode-item').forEach(button => {
                button.addEventListener('click', () => {
                    mode = button.value;
                    applyTheme();
                    try {
                        localStorage.setItem(storageKey, mode);
                    } catch {
                        // Keep the selected theme for this page.
                    }
                });
            });
            applyTheme();
        }

        if (document.body.dataset.pageId !== 'login-login') return;

        const heading = document.getElementById('kc-page-title');
        const description = document.getElementById('nightingale-login-description');
        if (heading && description) heading.after(description.content);

        for (const id of ['username', 'password']) {
            const input = document.getElementById(id);
            const label = input?.labels?.[0]?.textContent.trim();
            if (label) input.placeholder = '请输入' + label;
        }

        const services = document.querySelector('.nightingale-services');
        const notice = services?.querySelector('[data-service-notice]');
        const message = document.getElementById('nightingale-service-message')?.content.textContent ?? '';
        services?.addEventListener('click', (event) => {
          const service = event.target.closest('button');
          if (service && notice) {
            notice.textContent = service.hasAttribute('data-service-unavailable') ? message : '';
          }
        });
        if (services) document.querySelector('.gva-login-content')?.append(services);
    });
})();
