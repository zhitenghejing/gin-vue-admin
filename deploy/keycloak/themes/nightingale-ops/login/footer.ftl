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

<#macro content>
  <script type="module" src="${url.resourcesPath}/js/nightingale-ops.js"></script>
  <div class="nightingale-login-extras">
    <template id="nightingale-login-description">
      <p class="nightingale-subtitle">${msg("nightingaleSignInHint")}</p>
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
