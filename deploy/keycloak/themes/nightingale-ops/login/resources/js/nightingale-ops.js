const background = new Image();
background.fetchPriority = 'low';
background.src = new URL('../img/operations-background.webp', import.meta.url).href;
background.decode().then(() => document.body.classList.add('nightingale-background-ready')).catch(() => {});

if (document.body.dataset.pageId === 'login-login') {
  const heading = document.getElementById('kc-page-title');
  const description = document.getElementById('nightingale-login-description');
  if (heading && description) {
    heading.after(description.content.cloneNode(true));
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
}
