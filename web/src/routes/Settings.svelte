<script lang="ts">
  import { onMount } from 'svelte';
  import { api } from '$lib/api';

  let loading = $state(true);
  let saving = $state(false);
  let saved = $state(false);
  let error = $state('');

  // Server
  let port = $state('8989');
  // Ansible
  let ansibleDir = $state('/etc/ansible');
  let ansibleInventory = $state('/etc/ansible/hosts');
  // Puppet
  let puppetConfDir = $state('/etc/puppetlabs/puppet');
  // Auth
  let bypassSet = $state(false);
  let bypassSource = $state('');
  let newBypassToken = $state('');   // shown once, only after Generate
  let bypassMsg = $state('');
  let bypassScope = $state('full');
  let bypassScopeSource = $state('settings');
  let newBypassHash = $state('');

  // Service tokens (scoped, hashed; plaintext shown once at creation)
  let tokens: any[] = $state([]);
  let tokName = $state('vanguard');
  let tokScope = $state('read');
  let tokExpiry = $state(90);
  let tokCreating = $state(false);
  let tokError = $state('');
  let createdToken = $state('');
  let showRevoked = $state(false);
  let whoami = $state<any>(null);

  // Health checks
  let healthChecks: any[] = $state([]);
  let healthExpanded = $state(false);
  let healthSaving = $state(false);
  let editingCheck = $state<any>(null);  // check currently being edited
  let showAddCheck = $state(false);
  let newCheck = $state({ id: '', label: '', description: '', command: '', detail_command: '', enabled: true });

  async function load() {
    loading = true; error = '';
    try {
      const [whoRes, ansRes, portRes, bypassRes, hcRes] = await Promise.all([
        fetch('/auth/whoami').then(r => r.ok ? r.json() : null).catch(() => null),
        api.get<any>('/api/ansible/status'),
        fetch('/api/settings/server').then(r => r.ok ? r.json() : null).catch(() => null),
        fetch('/api/settings/auth').then(r => r.ok ? r.json() : null).catch(() => null),
        fetch('/api/health/checks').then(r => r.ok ? r.json() : null).catch(() => null),
      ]);
      whoami = whoRes;
      if (ansRes) { ansibleDir = ansRes.playbook_dir ?? '/etc/ansible'; ansibleInventory = ansRes.inventory ?? '/etc/ansible/hosts'; }
      if (portRes?.port) port = portRes.port;
      if (bypassRes) {
        bypassSet = !!bypassRes.bypass_token_set; bypassSource = bypassRes.bypass_token_source ?? '';
        bypassScope = bypassRes.bypass_scope || 'full'; bypassScopeSource = bypassRes.bypass_scope_source ?? 'settings';
      }
      await loadTokens();
      if (hcRes?.checks) healthChecks = hcRes.checks;
    } catch(e: any) { error = e.message; }
    finally { loading = false; }
  }

  async function save() {
    saving = true; saved = false; error = '';
    try {
      await Promise.all([
        api.put('/api/ansible/settings', { playbook_dir: ansibleDir, inventory: ansibleInventory }),
        api.put('/api/settings/server', { port }),
      ]);
      saved = true;
      setTimeout(() => saved = false, 3000);
    } catch(e: any) { error = e.message; }
    finally { saving = false; }
  }

  async function saveHealthChecks() {
    healthSaving = true;
    try {
      await fetch('/api/health/checks', {
        method: 'PUT',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ checks: healthChecks }),
      });
      saved = true; setTimeout(() => saved = false, 2500);
    } catch(e: any) { error = e.message; }
    finally { healthSaving = false; }
  }

  async function resetHealthChecks() {
    if (!confirm('Reset health checks to defaults?')) return;
    const res = await fetch('/api/health/checks', { method: 'DELETE' }).then(r => r.json()).catch(() => null);
    if (res?.checks) healthChecks = res.checks;
  }

  function addCheck() {
    if (!newCheck.id || !newCheck.label || !newCheck.command) return;
    healthChecks = [...healthChecks, { ...newCheck }];
    newCheck = { id: '', label: '', description: '', command: '', detail_command: '', enabled: true };
    showAddCheck = false;
  }

  function removeCheck(id: string) {
    if (!confirm('Remove this check?')) return;
    healthChecks = healthChecks.filter(c => c.id !== id);
  }

  function toggleCheck(id: string) {
    healthChecks = healthChecks.map(c => c.id === id ? { ...c, enabled: !c.enabled } : c);
  }

  const toHex = (buf: ArrayBuffer | Uint8Array) =>
    Array.from(new Uint8Array(buf)).map(b => b.toString(16).padStart(2, '0')).join('');

  async function generateToken() {
    const arr = new Uint8Array(32);
    crypto.getRandomValues(arr);
    newBypassToken = toHex(arr);
    newBypassHash = 'sha256:' + toHex(await crypto.subtle.digest('SHA-256', new TextEncoder().encode(newBypassToken)));
    bypassMsg = '';
  }

  async function saveBypass() {
    bypassMsg = ''; error = '';
    try {
      await api.put('/api/settings/auth', { bypass_token: newBypassToken });
      bypassSet = true; bypassSource = 'settings';
      bypassMsg = 'Saved and active now. Copy the token (and hash, for other servers) before leaving; the token is not shown again.';
    } catch(e: any) { error = e.message; }
  }

  async function saveBypassScope() {
    bypassMsg = ''; error = '';
    try {
      await api.put('/api/settings/auth', { bypass_scope: bypassScope });
      bypassMsg = `Scope set to ${bypassScope}. Active now.`;
    } catch(e: any) { error = e.message; }
  }

  async function clearBypass() {
    if (!confirm('Remove the SSO bypass token? Clients using it will stop working after restart.')) return;
    error = '';
    try {
      await api.put('/api/settings/auth', { clear: true });
      newBypassToken = '';
      if (bypassSource === 'settings') { bypassSet = false; bypassSource = ''; }
      bypassMsg = 'Cleared. The bypass token is disabled now.';
    } catch(e: any) { error = e.message; }
  }

  async function loadTokens() {
    const res = await fetch('/api/tokens').then(r => r.ok ? r.json() : null).catch(() => null);
    tokens = res?.tokens ?? [];
  }

  async function createServiceToken() {
    tokCreating = true; tokError = ''; createdToken = '';
    try {
      const res = await api.post<any>('/api/tokens', { name: tokName.trim(), scope: tokScope, expires_in_days: Number(tokExpiry) || 0 });
      createdToken = res.token;
      await loadTokens();
    } catch(e: any) {
      try { tokError = JSON.parse(e.message).error; } catch { tokError = e.message; }
    } finally { tokCreating = false; }
  }

  async function revokeServiceToken(t: any) {
    if (!confirm(`Revoke token "${t.name}"? Clients using it will be rejected immediately.`)) return;
    tokError = '';
    try { await api.delete(`/api/tokens/${t.id}`); await loadTokens(); }
    catch(e: any) { tokError = e.message; }
  }

  function copyText(text: string) {
    navigator.clipboard?.writeText(text);
  }

  function fmtDate(d: string | null) {
    return d ? new Date(d).toLocaleString() : '—';
  }

  const scopeBadge: Record<string, string> = { read: 'badge-blue', action: 'badge-yellow', admin: 'badge-red' };
  let visibleTokens = $derived(showRevoked ? tokens : tokens.filter(t => !t.revoked_at));

  async function logout() {
    await fetch('/auth/logout', { method: 'POST' });
    window.location.reload();
  }

  onMount(load);
</script>

<div class="settings-page">
  <div class="page-header">
    <div>
      <h1>Settings</h1>
      {#if whoami}
        <p class="subtitle">Logged in as <strong>{whoami.username}</strong> · {whoami.auth_backend}</p>
      {/if}
    </div>
    <div class="actions">
      {#if whoami}
        <button class="btn btn-ghost" onclick={logout}>Sign out</button>
      {/if}
      <button class="btn btn-primary" onclick={save} disabled={saving}
        style={saved ? 'background:var(--green);border-color:var(--green)' : ''}>
        {saving ? 'Saving…' : saved ? '✓ Saved' : 'Save settings'}
      </button>
    </div>
  </div>

  {#if error}<div class="alert alert-error" style="margin-bottom:1rem">{error}</div>{/if}

  {#if loading}
    {#each [1,2,3,4] as _}
      <div class="card skeleton" style="height:120px;margin-bottom:0.75rem"></div>
    {/each}
  {:else}
    <!-- Server -->
    <div class="card settings-section">
      <h2 class="section-title">Server</h2>
      <div class="form-grid">
        <div class="form-row">
          <label for="s-port">Web UI port</label>
          <input id="s-port" class="search-input mono" bind:value={port} placeholder="8989" />
          <span class="field-hint">Requires restart to take effect</span>
        </div>
      </div>
    </div>

    <!-- Ansible -->
    <div class="card settings-section">
      <h2 class="section-title">Ansible</h2>
      <div class="form-grid">
        <div class="form-row">
          <label for="a-dir">Playbook directory</label>
          <input id="a-dir" class="search-input mono" bind:value={ansibleDir} placeholder="/etc/ansible" />
        </div>
        <div class="form-row">
          <label for="a-inv">Inventory file</label>
          <input id="a-inv" class="search-input mono" bind:value={ansibleInventory} placeholder="/etc/ansible/hosts" />
        </div>
      </div>
    </div>

    <!-- Auth / SSO -->
    <div class="card settings-section">
      <h2 class="section-title">Authentication & SSO</h2>
      <div class="auth-info">
        {#if whoami?.pam_available}
          <span class="badge badge-green">PAM</span>
          <span style="font-size:0.82rem;color:var(--text-secondary)">Full PAM — supports LDAP, 2FA, system accounts</span>
        {:else}
          <span class="badge badge-yellow">Shadow</span>
          <span style="font-size:0.82rem;color:var(--text-secondary)">Using /etc/shadow + crypt(3)</span>
        {/if}
      </div>
      <div class="form-grid" style="margin-top:1rem">
        <div class="form-row" style="grid-column:1/-1">
          <label for="bypass-token">SSO bypass token <span class="field-hint">(one shared token you can deploy to many servers, e.g. for Webux Vanguard enrolment; stored only as a hash)</span></label>
          <div class="auth-info" style="padding:0.5rem 0.75rem">
            {#if bypassSet}
              <span class="badge badge-green">Set</span>
              <span style="font-size:0.78rem;color:var(--text-secondary)">
                {bypassSource === 'config' ? 'From config.yaml or WEBUX_BYPASS_TOKEN (overrides this page)' : 'Stored in Webux settings'} · scope <strong>{bypassScope}</strong> · value is write-only
              </span>
            {:else}
              <span class="badge badge-gray">Not set</span>
              <span style="font-size:0.78rem;color:var(--text-secondary)">Bypass is disabled</span>
            {/if}
          </div>
          {#if newBypassToken}
            <div style="display:flex;gap:0.5rem;margin-top:0.5rem">
              <input id="bypass-token" class="search-input mono" style="flex:1" readonly value={newBypassToken} />
              <button class="btn btn-ghost" onclick={() => copyText(newBypassToken)}>Copy</button>
              <button class="btn btn-primary" onclick={saveBypass} disabled={bypassSource === 'config'}>Save token</button>
            </div>
            <div style="display:flex;gap:0.5rem;margin-top:0.35rem;align-items:center">
              <span class="field-hint" style="margin:0;white-space:nowrap">Hash for config.yaml on other servers:</span>
              <input class="search-input mono" style="flex:1;font-size:0.7rem" readonly value={newBypassHash} />
              <button class="btn btn-ghost" onclick={() => copyText(newBypassHash)}>Copy</button>
            </div>
          {/if}
          <div style="display:flex;gap:0.5rem;margin-top:0.5rem;align-items:center">
            <label for="bypass-scope" style="font-size:0.75rem;color:var(--text-secondary)">Scope</label>
            <select id="bypass-scope" class="search-input" style="width:auto" bind:value={bypassScope} disabled={bypassScopeSource === 'config'}>
              <option value="full">full (everything)</option>
              <option value="admin">admin</option>
              <option value="action">action</option>
              <option value="read">read</option>
            </select>
            <button class="btn btn-ghost" onclick={saveBypassScope} disabled={bypassScopeSource === 'config'}>Apply scope</button>
            {#if bypassScopeSource === 'config'}<span class="field-hint" style="margin:0">Set in config.yaml or WEBUX_BYPASS_SCOPE</span>{/if}
          </div>
          <div style="display:flex;gap:0.5rem;margin-top:0.5rem">
            <button class="btn btn-ghost" onclick={generateToken} disabled={bypassSource === 'config'}>{bypassSet ? 'Generate replacement' : 'Generate'}</button>
            {#if bypassSet && bypassSource === 'settings'}
              <button class="btn btn-ghost" style="color:var(--red)" onclick={clearBypass}>Clear</button>
            {/if}
          </div>
          {#if bypassMsg}<span class="field-hint">{bypassMsg}</span>{/if}
          <span class="field-hint">Clients send it in the <code class="mono">X-Webux-Token</code> header (and may name the operator in <code class="mono">X-Webux-Actor</code>). API clients get no session; browsers behind an SSO proxy get one session cookie.</span>
        </div>
      </div>
    </div>

    <!-- Service tokens -->
    <div class="card settings-section">
      <h2 class="section-title">Service tokens</h2>
      <div style="font-size:0.75rem;color:var(--text-tertiary);margin-bottom:0.75rem">
        Scoped API tokens for machine clients such as Webux Vanguard. Send as
        <code class="mono">Authorization: Bearer wxt_…</code>; optionally name the operator with
        <code class="mono">X-Webux-Actor</code> for the audit log. Only a hash is stored.
        <br /><strong>read</strong>: view-only API and event stream (no file contents, databases or settings).
        <strong>action</strong>: read plus service/container actions, package upgrades, Puppet runs, user lock/unlock.
        <strong>admin</strong>: everything except settings, tokens and terminal; root-equivalent.
      </div>

      {#if tokError}<div class="alert alert-error" style="margin-bottom:0.75rem">{tokError}</div>{/if}

      {#if createdToken}
        <div class="alert alert-info new-token">
          <div style="font-size:0.78rem;margin-bottom:0.4rem">Copy this token now. It will not be shown again.</div>
          <div style="display:flex;gap:0.5rem">
            <input class="search-input mono" style="flex:1" readonly value={createdToken} />
            <button class="btn btn-ghost" onclick={() => copyText(createdToken)}>Copy</button>
            <button class="btn btn-ghost" onclick={() => createdToken = ''}>Done</button>
          </div>
        </div>
      {/if}

      <div class="token-form">
        <div class="form-row">
          <label for="tok-name">Name</label>
          <input id="tok-name" class="search-input mono" bind:value={tokName} placeholder="vanguard" />
        </div>
        <div class="form-row">
          <label for="tok-scope">Scope</label>
          <select id="tok-scope" class="search-input" bind:value={tokScope}>
            <option value="read">read</option>
            <option value="action">action</option>
            <option value="admin">admin</option>
          </select>
        </div>
        <div class="form-row">
          <label for="tok-exp">Expires (days, 0 = never)</label>
          <input id="tok-exp" class="search-input mono" type="number" min="0" max="3650" bind:value={tokExpiry} />
        </div>
        <button class="btn btn-primary" onclick={createServiceToken} disabled={tokCreating || !tokName.trim()}>
          {tokCreating ? 'Creating…' : 'Create token'}
        </button>
      </div>

      {#if visibleTokens.length}
        <table class="data-table" style="margin-top:0.875rem">
          <thead>
            <tr><th>Name</th><th>Scope</th><th>ID</th><th>Created</th><th>Expires</th><th>Last used</th><th></th></tr>
          </thead>
          <tbody>
            {#each visibleTokens as t (t.id)}
              <tr class:revoked={t.revoked_at}>
                <td class="mono">{t.name}</td>
                <td><span class="badge {scopeBadge[t.scope] ?? 'badge-gray'}">{t.scope}</span></td>
                <td class="mono" style="color:var(--text-tertiary)">{t.id}</td>
                <td title={t.created_by ? `by ${t.created_by}` : ''}>{fmtDate(t.created_at)}</td>
                <td>{t.expires_at ? fmtDate(t.expires_at) : 'never'}</td>
                <td title={t.last_used_ip}>{fmtDate(t.last_used_at)}</td>
                <td style="text-align:right">
                  {#if t.revoked_at}
                    <span class="badge badge-gray">revoked</span>
                  {:else}
                    <button class="btn btn-ghost" style="font-size:0.7rem;color:var(--red)" onclick={() => revokeServiceToken(t)}>Revoke</button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      {:else}
        <div class="field-hint" style="margin-top:0.75rem">No active service tokens.</div>
      {/if}
      {#if tokens.some(t => t.revoked_at)}
        <label class="toggle-label" style="margin-top:0.5rem;font-size:0.75rem;color:var(--text-tertiary)">
          <input type="checkbox" bind:checked={showRevoked} /> Show revoked
        </label>
      {/if}
    </div>

    <!-- Health Checks -->
    <div class="card settings-section">
      <div style="display:flex;align-items:center;justify-content:space-between;margin-bottom:0.75rem">
        <h2 class="section-title" style="margin:0">Health Checks</h2>
        <div style="display:flex;gap:0.5rem">
          <button class="btn btn-ghost" onclick={resetHealthChecks} style="font-size:0.75rem">Reset to defaults</button>
          <button class="btn btn-ghost" onclick={() => showAddCheck = true} style="font-size:0.75rem">+ Add check</button>
          <button class="btn btn-primary" onclick={saveHealthChecks} disabled={healthSaving} style="font-size:0.75rem">
            {healthSaving ? 'Saving…' : 'Save checks'}
          </button>
        </div>
      </div>

      <div style="font-size:0.75rem;color:var(--text-tertiary);margin-bottom:0.75rem">
        Each check runs a shell command — exit code 0 = pass, non-zero = fail. The detail command provides expanded info shown on click.
      </div>

      <!-- Check list -->
      <div class="check-editor-list">
        {#each healthChecks as check, i (check.id)}
          <div class="check-editor-row" class:disabled={!check.enabled}>
            <div class="check-editor-main">
              <label class="toggle-label" style="margin-right:0.5rem">
                <input type="checkbox" checked={check.enabled} onchange={() => toggleCheck(check.id)} />
              </label>
              <div class="check-editor-info">
                <span class="mono" style="font-weight:600;font-size:0.82rem">{check.label}</span>
                <span style="font-size:0.72rem;color:var(--text-tertiary)">{check.description}</span>
              </div>
              <div class="check-editor-actions">
                <button class="btn btn-ghost" style="font-size:0.7rem"
                  onclick={() => editingCheck = editingCheck?.id === check.id ? null : { ...check, _idx: i }}>
                  {editingCheck?.id === check.id ? 'Done' : 'Edit'}
                </button>
                <button class="btn btn-ghost" style="font-size:0.7rem;color:var(--red)"
                  onclick={() => removeCheck(check.id)}>✕</button>
              </div>
            </div>

            {#if editingCheck?.id === check.id}
              <div class="check-editor-form">
                <div class="form-row">
                  <label>Check command (exit 0 = pass)</label>
                  <textarea class="search-input mono" rows="2" style="font-size:0.75rem;resize:vertical"
                    bind:value={editingCheck.command}
                    onblur={() => { healthChecks = healthChecks.map(c => c.id === editingCheck.id ? { ...editingCheck } : c); }}
                  ></textarea>
                </div>
                <div class="form-row">
                  <label>Detail command (shown on expand)</label>
                  <textarea class="search-input mono" rows="2" style="font-size:0.75rem;resize:vertical"
                    bind:value={editingCheck.detail_command}
                    onblur={() => { healthChecks = healthChecks.map(c => c.id === editingCheck.id ? { ...editingCheck } : c); }}
                  ></textarea>
                </div>
                <div class="form-row">
                  <label>Description</label>
                  <input class="search-input" bind:value={editingCheck.description}
                    onblur={() => { healthChecks = healthChecks.map(c => c.id === editingCheck.id ? { ...editingCheck } : c); }}
                  />
                </div>
              </div>
            {/if}
          </div>
        {/each}
      </div>

      <!-- Add check modal -->
      {#if showAddCheck}
        <div class="add-check-form">
          <div class="form-grid">
            <div class="form-row">
              <label>ID (unique, no spaces)</label>
              <input class="search-input mono" bind:value={newCheck.id} placeholder="my_check" />
            </div>
            <div class="form-row">
              <label>Label</label>
              <input class="search-input" bind:value={newCheck.label} placeholder="My check" />
            </div>
            <div class="form-row" style="grid-column:1/-1">
              <label>Description</label>
              <input class="search-input" bind:value={newCheck.description} placeholder="What this checks" />
            </div>
            <div class="form-row" style="grid-column:1/-1">
              <label>Check command (exit 0 = pass)</label>
              <textarea class="search-input mono" rows="2" style="font-size:0.75rem"
                bind:value={newCheck.command} placeholder="test -f /etc/myapp/config"></textarea>
            </div>
            <div class="form-row" style="grid-column:1/-1">
              <label>Detail command (optional)</label>
              <textarea class="search-input mono" rows="2" style="font-size:0.75rem"
                bind:value={newCheck.detail_command} placeholder="cat /etc/myapp/config | head -5"></textarea>
            </div>
          </div>
          <div style="display:flex;gap:0.5rem;margin-top:0.75rem">
            <button class="btn btn-primary" onclick={addCheck}
              disabled={!newCheck.id || !newCheck.label || !newCheck.command}>
              Add check
            </button>
            <button class="btn btn-ghost" onclick={() => showAddCheck = false}>Cancel</button>
          </div>
        </div>
      {/if}
    </div>

    <!-- About -->
    <div class="card settings-section">
      <h2 class="section-title">About</h2>
      <div class="about-grid">
        <div class="about-item"><span class="about-label">Auth backend</span><code class="mono about-val">{whoami?.auth_backend ?? '—'}</code></div>
        <div class="about-item"><span class="about-label">License</span><span class="about-val">AGPL-3.0</span></div>
        <div class="about-item"><span class="about-label">Source</span><a href="https://github.com/brendan4linux/webux" target="_blank" rel="noreferrer" class="about-val">github.com/brendan4linux/webux</a></div>
      </div>
    </div>
  {/if}
</div>

<style>
.settings-page { max-width: 800px; padding-bottom: 220px; }
.settings-section { margin-bottom: 0.75rem; padding: 1.25rem; }
.section-title { font-size: 0.9rem; font-weight: 600; margin-bottom: 1rem; color: var(--text-primary); border-bottom: 1px solid var(--border-subtle); padding-bottom: 0.5rem; }
.form-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 0.875rem; }
.form-row { display: flex; flex-direction: column; gap: 0.3rem; }
.form-row label { font-size: 0.75rem; color: var(--text-secondary); font-weight: 500; }
.field-hint { font-size: 0.7rem; color: var(--text-tertiary); margin-top: 0.2rem; }
.auth-info { display: flex; align-items: center; gap: 0.625rem; padding: 0.75rem; background: var(--bg-raised); border-radius: var(--r-md); }
.toggle-label { display: flex; align-items: center; gap: 0.4rem; font-size: 0.85rem; cursor: pointer; }
.about-grid { display: flex; flex-direction: column; gap: 0.5rem; }
.about-item { display: flex; gap: 1rem; font-size: 0.85rem; }
.about-label { color: var(--text-tertiary); width: 120px; flex-shrink: 0; }
.about-val { color: var(--text-secondary); }

/* Health check editor */
.check-editor-list { display: flex; flex-direction: column; gap: 0.25rem; }
.check-editor-row { background: var(--bg-raised); border-radius: var(--r-md); border: 1px solid var(--border-subtle); overflow: hidden; }
.check-editor-row.disabled { opacity: 0.55; }
.check-editor-main { display: flex; align-items: center; gap: 0.625rem; padding: 0.625rem 0.75rem; }
.check-editor-info { display: flex; flex-direction: column; gap: 2px; flex: 1; }
.check-editor-actions { display: flex; gap: 0.25rem; flex-shrink: 0; }
.check-editor-form { border-top: 1px solid var(--border-subtle); padding: 0.75rem; display: flex; flex-direction: column; gap: 0.625rem; background: var(--bg-base); }
.token-form { display: grid; grid-template-columns: 1.4fr 1fr 1fr auto; gap: 0.75rem; align-items: end; }
.new-token { margin-bottom: 0.75rem; }
tr.revoked { opacity: 0.5; }
.add-check-form { margin-top: 0.75rem; background: var(--bg-raised); border-radius: var(--r-md); padding: 1rem; border: 1px solid var(--border-default); }
</style>
