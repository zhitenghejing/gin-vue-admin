<#macro service name status icon available>
  <button class="nightingale-service" type="button" aria-pressed="${available?c}"<#if !available> data-service-unavailable</#if>>
    <svg aria-hidden="true" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round">
      <#if icon == "server">
        <rect x="2" y="2" width="20" height="8" rx="2" />
        <rect x="2" y="14" width="20" height="8" rx="2" />
        <path d="M6 6h.01M6 18h.01" />
      <#elseif icon == "cpu">
        <rect x="4" y="4" width="16" height="16" rx="2" />
        <rect x="8" y="8" width="8" height="8" rx="1" />
        <path d="M9 1v3m6-3v3M9 20v3m6-3v3M1 9h3m-3 6h3m16-6h3m-3 6h3" />
      <#else>
        <ellipse cx="12" cy="5" rx="9" ry="3" />
        <path d="M3 5v14a9 3 0 0 0 18 0V5M3 12a9 3 0 0 0 18 0" />
      </#if>
    </svg>
    <span class="nightingale-service-copy">
      <strong>${msg(name)}</strong><span>${msg(status)}</span>
    </span>
  </button>
</#macro>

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
  <div class="nightingale-login-extras">
    <template id="nightingale-login-description">
      <p class="gva-login-subtitle">${msg("nightingaleSignInHint")}</p>
    </template>
    <#if client?? && client.baseUrl?has_content && client.baseUrl?starts_with("https://")>
      <div class="nightingale-local">
        <a href="${client.baseUrl?remove_ending("/")}/login?admin">${msg("nightingaleLocalAdmin")} <span aria-hidden="true">→</span></a>
      </div>
    </#if>
    <nav class="nightingale-services" aria-label="${msg('nightingaleServices')}">
      <@service name="nightingaleInfrastructure" status="nightingaleActive" icon="server" available=true />
      <@service name="nightingaleCompute" status="nightingaleUnavailable" icon="cpu" available=false />
      <@service name="nightingaleDatabase" status="nightingaleUnavailable" icon="database" available=false />
      <p class="nightingale-service-notice" data-service-notice role="status" aria-live="polite"></p>
      <template id="nightingale-service-message">${msg("nightingaleServiceHint")}</template>
    </nav>
  </div>
</#macro>
