<#macro mode value label>
  <button class="gva-theme-mode-item" type="button" value="${value}" title="${label}" aria-label="${label}">
    <svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round">
      <#nested>
    </svg>
    <span>${label}</span>
  </button>
</#macro>

<#macro content>
  <template id="gva-login-theme">
    <div class="gva-theme-mode-selector" role="group" aria-label="切换主题">
      <@mode value="light" label="浅色">
        <circle cx="12" cy="12" r="4.3"/>
        <path d="M12 1.5v2M12 20.5v2M1.5 12h2M20.5 12h2M4.6 4.6 6 6m12 12 1.4 1.4M4.6 19.4 6 18M18 6l1.4-1.4"/>
      </@mode>
      <@mode value="dark" label="深色">
        <path d="M21 13a9.25 9.25 0 0 1-10-10A9.1 9.1 0 1 0 21 13Z"/>
      </@mode>
      <@mode value="auto" label="跟随系统">
        <rect x="2" y="3.5" width="20" height="13.5" rx="2"/>
        <path d="M8 21h8m-4-4v4"/>
      </@mode>
    </div>
  </template>
  <p class="gva-login-help" lang="zh-Hans">${msg("gvaContactAdmin")}</p>
  <template id="gva-login-description">
    <p class="gva-login-subtitle" lang="zh-Hans">${msg("gvaCompanyAccount")}</p>
  </template>
</#macro>
