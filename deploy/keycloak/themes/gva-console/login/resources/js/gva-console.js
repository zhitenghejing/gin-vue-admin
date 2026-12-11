document.addEventListener('DOMContentLoaded', () => {
    if (document.documentElement.lang === 'en') {
        document.documentElement.lang = 'zh-Hans';
    }

    if (document.body.dataset.pageId !== 'login-login') {
        return;
    }

    const heading = document.getElementById('kc-page-title');
    const description = document.getElementById('gva-login-description');
    if (heading && description) {
        heading.after(description.content.cloneNode(true));
    }

    for (const id of ['username', 'password']) {
        const input = document.getElementById(id);
        const label = input?.labels?.[0]?.textContent.trim();
        if (label) {
            input.placeholder = '请输入' + label;
        }
    }

    const help = document.querySelector('.gva-login-help');
    const resetLink = document.querySelector('#kc-form-login .pf-v5-c-form__helper-text a');
    if (help && resetLink) {
        help.replaceChildren(resetLink);
    }
});
