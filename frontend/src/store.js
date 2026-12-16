// Состояние панели и запросы к API. Экраны читают и меняют его напрямую.
import { ref, computed } from 'vue'
import QRCode from 'qrcode'
import { t, lang } from './i18n'

// ================= АВТОРИЗАЦИЯ =================
export const token = ref(localStorage.getItem('token') || '')

export const logout = () => {
  token.value = ''
  localStorage.removeItem('token')
}

// Запрос к API с токеном; 401 — разлогиниваем
export const apiCall = async (url, options = {}) => {
  const headers = {
    'Content-Type': 'application/json',
    'Authorization': `Bearer ${token.value}`,
    ...options.headers
  }
  const res = await fetch(url, { ...options, headers })
  if (res.status === 401) {
    logout()
    throw new Error('Session expired')
  }
  return res
}

export const readError = async (res) => {
  const data = await res.json().catch(() => null)
  return data?.error || res.statusText || t('httpError', { status: res.status })
}

const requireOK = async (res) => {
  if (!res.ok) throw new Error(await readError(res))
  return res
}

// Вход. С двухфакторным входом сервер сначала отвечает need_code — тогда спрашиваем код.
export class NeedCode extends Error {}
export const login = async (password, code = '') => {
  const res = await fetch('api/login', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ password, code })
  })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) {
    if (data.need_code) throw new NeedCode(code ? data.error : '')
    if (res.status === 429) throw new Error(t('tooManyAttempts'))
    throw new Error(t('wrongPassword'))
  }
  token.value = data.token
  localStorage.setItem('token', data.token)
  loadAll(true)
}

// Свежая копия базы — файлом на компьютер администратора
export const downloadBackup = async () => {
  try {
    const res = await apiCall('api/backup')
    if (!res.ok) {
      alert(await readError(res))
      return
    }
    const name = (res.headers.get('Content-Disposition') || '').match(/filename="?([^"]+)"?/)?.[1] || 'kvn-backup.sqlite'
    const url = URL.createObjectURL(await res.blob())
    const a = document.createElement('a')
    a.href = url
    a.download = name
    a.click()
    URL.revokeObjectURL(url)
  } catch (error) {
    console.error(error)
  }
}

const sendBackup = async (path, file, signal) => {
  const res = await apiCall(path, {
    method: 'POST', headers: { 'Content-Type': 'application/octet-stream' }, body: file, signal
  })
  if (!res.ok) throw new Error(await readError(res))
  return await res.json()
}
export const previewBackup = (file, signal) => sendBackup('api/backup/preview', file, signal)
export const restoreBackup = (file) => sendBackup('api/backup/restore', file)

// ================= ФОРМАТИРОВАНИЕ =================
export const GB = 1073741824
export const used = (u) => u.TrafficUp + u.TrafficDown
export const fmtGB = (bytes) => {
  const gb = bytes / GB
  return gb >= 100 ? gb.toFixed(0) : gb >= 10 ? gb.toFixed(1) : gb.toFixed(2)
}
const locale = () => (lang.value === 'ru' ? 'ru-RU' : 'en-GB')
export const fmtDate = (iso) => new Date(iso).toLocaleDateString(locale())
export const fmtDateTime = (iso) => new Date(iso).toLocaleString(locale(), { day: '2-digit', month: '2-digit', hour: '2-digit', minute: '2-digit' })
export const isExpired = (u) => u.ExpiresAt && new Date(u.ExpiresAt) < new Date()
// Доля квоты, 0–100; без квоты — null
export const quotaPct = (u) => {
  if (!u.TrafficQuota) return null
  const bytes = used(u)
  return bytes >= u.TrafficQuota ? 100 : Math.min(99, Math.round((bytes / u.TrafficQuota) * 100))
}
export const subLink = (u) => `${window.location.origin}/sub/${u.SubToken || u.ID}`

// «12 с назад», «5 мин назад»…
export const ago = (iso) => {
  if (!iso || iso.startsWith('0001')) return t('never')
  const s = Math.max(0, Math.round((Date.now() - new Date(iso)) / 1000))
  if (s < 60) return t('agoSec', { n: s })
  if (s < 3600) return t('agoMin', { n: Math.round(s / 60) })
  if (s < 86400) return t('agoHour', { n: Math.round(s / 3600) })
  return t('agoDay', { n: Math.round(s / 86400) })
}

// ================= ПОЛЬЗОВАТЕЛИ =================
export const users = ref([])
export const loadingUsers = ref(false)
export const usersError = ref('')

function listLoader(path, list, loading, message) {
  let latest = 0
  return async () => {
    if (!token.value) return
    const request = ++latest
    const session = token.value
    const isCurrent = () => request === latest && token.value === session
    loading.value = true
    try {
      const res = await requireOK(await apiCall(path))
      const data = await res.json()
      if (data !== null && !Array.isArray(data)) throw new Error(t('invalidResponse'))
      if (isCurrent()) {
        list.value = data ?? []
        message.value = ''
      }
    } catch (error) {
      if (isCurrent()) message.value = error.message
    } finally {
      if (request === latest) loading.value = false
    }
  }
}

export const fetchUsers = listLoader('api/users', users, loadingUsers, usersError)

// Окно пользователя: null — закрыто, {} с editing=null — создание
export const userModal = ref(null)
const dateInput = (iso) => (iso ? iso.slice(0, 10) : '')
const quotaInput = (bytes) => bytes ? +(bytes / GB).toFixed(2) || bytes / GB : 0

export const openUserModal = (user = null) => {
  userModal.value = {
    editing: user,
    form: user
      ? { name: user.Name, ipLimit: user.IPLimit, quotaGB: quotaInput(user.TrafficQuota), expires: dateInput(user.ExpiresAt) }
      : { name: '', ipLimit: 5, quotaGB: 0, expires: '' }
  }
}

export const saveUser = async () => {
  const modal = userModal.value
  const { editing, form: f } = modal
  if (!f.name) return
  const quota = Number(f.quotaGB) || 0
  const expiry = f.expires ? `${f.expires}T23:59:59Z` : null
  const body = {
    name: f.name,
    ip_limit: Number(f.ipLimit) || 0,
    traffic_quota: editing && quota === quotaInput(editing.TrafficQuota)
      ? editing.TrafficQuota : Math.round(quota * GB),
    // Срок — до конца выбранного дня по UTC, как при импорте
    expires_at: editing && f.expires === dateInput(editing.ExpiresAt)
      ? editing.ExpiresAt : expiry
  }
  const res = editing
    ? await apiCall(`api/users/${editing.ID}`, { method: 'PATCH', body: JSON.stringify(body) })
    : await apiCall('api/users', { method: 'POST', body: JSON.stringify(body) })
  await requireOK(res)
  if (userModal.value === modal) userModal.value = null
  await fetchUsers()
}

// Действия из окна правки: сброс трафика, новая ссылка, новый ключ
export const userAction = async (path, body, confirmKey) => {
  if (confirmKey && !confirm(t(confirmKey))) return
  const res = await apiCall(`api/users/${userModal.value.editing.ID}/${path}`, { method: 'POST', body: body ? JSON.stringify(body) : undefined })
  if (!res.ok) {
    alert(await readError(res))
    return
  }
  userModal.value.editing = await res.json()
  await fetchUsers()
  alert(t('done'))
}

export const importUsers = async (text) => {
  const res = await apiCall('api/users/import', { method: 'POST', body: JSON.stringify({ text }) })
  const data = await res.json().catch(() => null)
  if (!res.ok) return { error: data?.error || res.statusText || t('httpError', { status: res.status }), problems: data?.problems || [] }
  if (typeof data?.created !== 'number') throw new Error(t('invalidResponse'))
  alert(t('imported', { n: data.created }))
  await fetchUsers()
  return null
}

export const toggleUserStatus = async (user) => {
  const status = user.Status === 'active' ? 'blocked' : 'active'
  try {
    await requireOK(await apiCall(`api/users/${user.ID}/status`, { method: 'PATCH', body: JSON.stringify({ status }) }))
    await fetchUsers()
  } catch (error) {
    if (token.value) alert(error.message)
  }
}

export const deleteUser = async (user) => {
  if (!confirm(t('confirmDeleteUser'))) return
  try {
    await requireOK(await apiCall(`api/users/${user.ID}`, { method: 'DELETE' }))
    await fetchUsers()
  } catch (error) {
    if (token.value) alert(error.message)
  }
}

// Окно «поделиться»: QR и ссылка
export const shareUser = ref(null)
export const shareQR = ref('')
export const openShare = async (user) => {
  shareUser.value = user
  shareQR.value = ''
  shareQR.value = await QRCode.toDataURL(subLink(user), { width: 256, margin: 2 })
}

export const copySubLink = async (user) => {
  try {
    await navigator.clipboard.writeText(subLink(user))
    alert(t('linkCopied') + subLink(user))
  } catch (e) {
    prompt(t('copyLink'), subLink(user)) // без HTTPS буфер обмена недоступен
  }
}

// ================= НОДЫ =================
export const nodes = ref([])
export const loadingNodes = ref(false)
export const nodesError = ref('')
export const fetchNodes = listLoader('api/nodes', nodes, loadingNodes, nodesError)

// Окно установки ноды: null — закрыто; redeployIP — «переустановить эту ноду»
export const nodeModal = ref(null)
export const openDeploy = () => {
  nodeModal.value = { redeployIP: '', ip: '', type: 'bridge', sni: '', selfStealDomain: '', password: '', message: '',
    sshPort: 22, sshViaBridge: '', warpTransit: false }
}
export const openRedeploy = (ip) => {
  const n = nodes.value.find(x => x.IP === ip)
  nodeModal.value = { redeployIP: ip, ip: '', type: n?.Type, password: '', message: '', byKey: !!n && hasPanelKey(n),
    sshPort: n?.SSHPort || 22, sshViaBridge: n?.SSHViaBridge || '', warpTransit: !!n?.WarpTransit }
}

export const deployBridges = computed(() => nodes.value.filter(n =>
  n.Type === 'bridge' && hasPanelKey(n) && !n.SSHViaBridge && n.IP !== (nodeModal.value?.redeployIP || nodeModal.value?.ip)
))

export const deployNode = async () => {
  const m = nodeModal.value
  if ((!m.ip && !m.redeployIP) || (!m.password && !m.byKey)) return
  const ssh = { ssh_port: Number(m.sshPort || 22), ssh_via_bridge: m.sshViaBridge, warp_transit: m.type === 'bridge' && m.warpTransit }
  const res = m.redeployIP
    ? await apiCall(`api/nodes/${encodeURIComponent(m.redeployIP)}/redeploy`, { method: 'POST', body: JSON.stringify({ password: m.password, ...ssh }) })
    : await apiCall('api/nodes', { method: 'POST', body: JSON.stringify({ ip: m.ip, type: m.type, password: m.password, sni: m.sni, self_steal_domain: m.selfStealDomain, ...ssh }) })
  await requireOK(res)
  m.message = t('deployStarted')
  m.password = ''
  setTimeout(() => {
    if (nodeModal.value === m) nodeModal.value = null
    fetchNodes()
  }, 3000)
}

const patchNode = async (node, body) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}`, { method: 'PATCH', body: JSON.stringify(body) })
  if (!res.ok) {
    alert(await readError(res))
    return
  }
  await fetchNodes()
}

export const installBridgeWARP = async (node) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/install-warp`, { method: 'POST' })
  if (!res.ok) throw new Error(await readError(res))
}

export const installNodeAWG = async (node) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/install-awg`, { method: 'POST' })
  if (!res.ok) throw new Error(await readError(res))
}

export const setWarpTransit = (node, enabled) => patchNode(node, { warp_transit: enabled })
export const setHy2PublicTLS = (node, enabled) => patchNode(node, { hy2_public_tls: enabled })

export const editSNI = async (node) => {
  const sni = prompt(t('sniPrompt'), node.SNI)
  if (!sni || sni === node.SNI) return
  await patchNode(node, { sni: sni.trim() })
}

export const enableSelfSteal = async (node, domain) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/self-steal`, {
    method: 'POST', body: JSON.stringify({ domain })
  })
  if (!res.ok) throw new Error(await readError(res))
  await fetchNodes()
}

// Обновление панели: выполняет агент моста на сервере мастера (снаружи контейнера)
export const isLocalBridge = (n) => n.LocalBridge || (!!n.RealityDest && !n.SelfStealDomain)
export const panelNode = computed(() => nodes.value.find(isLocalBridge) || null)
export const panelUpdating = (n) => !!n && (n.PendingAction === 'update-panel' || n.ActionResult === 'update-panel: отправлено')
export const setPanelChannel = async (ch) => {
  const res = await apiCall('api/panel-channel', { method: 'PUT', body: JSON.stringify({ channel: ch }) })
  if (!res.ok) {
    alert(await readError(res))
    return
  }
  panelChannel.value = ch
}
export const updatePanel = async () => {
  const n = panelNode.value
  if (!n || !confirm(t('pu.confirm') + (panelChannel.value === 'beta' ? '\n\n' + t('pu.betaWarn') : ''))) return false
  const res = await apiCall(`api/nodes/${encodeURIComponent(n.IP)}/action`, { method: 'POST', body: JSON.stringify({ action: 'update-panel' }) })
  if (!res.ok) {
    alert(await readError(res))
    return false
  }
  await fetchNodes()
  return true
}

// Подбор SNI: агент сканирует соседей ноды, итог приходит в node.SNIScan (JSON)
export const sniScanOf = (node) => { try { return node.SNIScan ? JSON.parse(node.SNIScan) : null } catch (e) { return null } }
export const startSNIScan = async (node) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/action`, { method: 'POST', body: JSON.stringify({ action: 'scan-sni' }) })
  if (!res.ok) {
    alert(await readError(res))
    return false
  }
  await fetchNodes()
  return true
}
export const applySNI = async (node, sni) => {
  if (!confirm(t('sn.applyConfirm', { sni, name: nodeName(node) }))) return
  await patchNode(node, { sni })
}

export const editLabel = async (node) => {
  const label = prompt(t('labelPrompt'), node.Label || '')
  if (label === null || label.trim() === (node.Label || '')) return
  await patchNode(node, { label: label.trim() })
}

export const editCDN = async (node) => {
  const cdn = prompt(t('cdnPrompt'), node.CDNDomain || '')
  if (cdn === null || cdn.trim() === (node.CDNDomain || '')) return
  await patchNode(node, { cdn: cdn.trim() })
}

export const deleteNode = async (node) => {
  if (!confirm(t('confirmDeleteNode', { ip: node.IP }))) return
  try {
    await requireOK(await apiCall(`api/nodes/${encodeURIComponent(node.IP)}`, { method: 'DELETE' }))
    await fetchNodes()
  } catch (error) {
    if (token.value) alert(error.message)
  }
}

export const nodeName = (n) => n.Label || n.IP
export const bridges = computed(() => nodes.value.filter(n => n.Type === 'bridge'))
export const exits = computed(() => nodes.value.filter(n => n.Type === 'exit'))
// Одиночный режим: выходных нод нет, мост сам выпускает трафик (и сам ходит в WARP)
export const hasExits = computed(() => exits.value.length > 0)

// ================= НАСТРОЙКИ (маршрутизация, протоколы, обновления) =================
export const routing = ref(null)
export const regions = ref({})
export const fingerprints = ref([])
export const warpTemplates = ref({})
export const warpRulesText = ref('')
export const bridgeDirectText = ref('')
// Хэш агента на мастере: нода с другим хэшем обновится сама при следующей синхронизации
export const agentSHA = ref('')
export const panelVersion = ref('')
export const panelChannel = ref('stable') // stable — образ latest, beta — тестовый
export const saving = ref(false)
export const saveMessage = ref('')
export const saveError = ref('')

const toLines = (list) => (list || []).join('\n')
const fromLines = (text) => text.split('\n').map(s => s.trim()).filter(Boolean)
const routingDraft = () => JSON.stringify([routing.value, warpRulesText.value, bridgeDirectText.value])
let savedRoutingDraft = routingDraft()
let routingRevision = 0

function setRouting(data) {
  routing.value = data
  warpRulesText.value = toLines(data.warp_rules)
  bridgeDirectText.value = toLines(data.bridge_direct)
  savedRoutingDraft = routingDraft()
}

export const fetchSettings = async (resetDrafts = false) => {
  if (!token.value) return
  const revision = routingRevision
  try {
    const res = await requireOK(await apiCall('api/settings'))
    const data = await res.json()
    if (revision !== routingRevision) return
    if (data.routing && (resetDrafts || routingDraft() === savedRoutingDraft)) setRouting(data.routing)
    regions.value = data.regions
    warpTemplates.value = data.warp_templates
    fingerprints.value = data.fingerprints || []
    agentSHA.value = data.agent_sha || ''
    panelVersion.value = data.version || ''
    panelChannel.value = data.panel_channel || 'stable'
  } catch (error) {
    console.error(error)
  }
}

export const addTemplate = (name) => {
  const current = fromLines(warpRulesText.value)
  for (const rule of warpTemplates.value[name] || []) {
    if (!current.includes(rule)) current.push(rule)
  }
  warpRulesText.value = toLines(current)
}

// Одни настройки на экранах «Протоколы», «Маршрутизация» и «Настройки»: сохраняем целиком
export const saveSettings = async () => {
  saving.value = true
  saveMessage.value = ''
  saveError.value = ''
  const submitted = routingDraft()
  routingRevision++
  try {
    const res = await apiCall('api/settings', {
      method: 'PUT',
      body: JSON.stringify({
        ...routing.value,
        warp_rules: fromLines(warpRulesText.value),
        bridge_direct: fromLines(bridgeDirectText.value)
      })
    })
    const data = await (await requireOK(res)).json()
    routingRevision++
    if (routingDraft() === submitted) {
      setRouting(data)
    } else {
      savedRoutingDraft = submitted
    }
    saveMessage.value = t('saved')
    setTimeout(() => { saveMessage.value = '' }, 2000)
    fetchPreview()
  } catch (error) {
    saveError.value = error.message
  } finally {
    saving.value = false
  }
}

export const latestXray = ref('')
export const latestXrayError = ref('')
export const fetchLatestXray = async () => {
  latestXrayError.value = ''
  const res = await apiCall('api/xray/latest')
  const data = await res.json()
  if (!res.ok) {
    latestXrayError.value = data.error
    return
  }
  latestXray.value = data.version
}

export const agentPending = (n) => !!(agentSHA.value && n.AgentVersion && n.AgentVersion !== agentSHA.value)
export const xrayPending = (n) => !!(n.EffectiveXrayVersion && n.XrayVersion && n.EffectiveXrayVersion !== n.XrayVersion)
export const saveNodeXrayTarget = async (node, version) => {
  await requireOK(await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/xray-target`, {
    method: 'PUT', body: JSON.stringify({ version }),
  }))
  await fetchNodes()
}

// Серверы в подписке при сохранённых настройках
export const preview = ref([])
export const fetchPreview = async () => {
  if (!token.value) return
  try {
    const res = await apiCall('api/sub-preview')
    if (res.ok) preview.value = await res.json()
  } catch (error) {
    console.error(error)
  }
}

// ================= СТРАНИЦА ПОДПИСКИ =================
export const page = ref(null)
export const pageDefaults = ref(null)
export const platforms = ref([])
let savedPageDraft = JSON.stringify(page.value)
let pageRevision = 0

function setPage(data) {
  page.value = data
  savedPageDraft = JSON.stringify(data)
}

export const fetchPage = async (resetDrafts = false) => {
  if (!token.value) return
  const revision = pageRevision
  try {
    const res = await requireOK(await apiCall('api/page-settings'))
    const data = await res.json()
    if (revision !== pageRevision) return
    if (resetDrafts || JSON.stringify(page.value) === savedPageDraft) setPage(data.page)
    pageDefaults.value = data.defaults
    platforms.value = data.platforms
  } catch (error) {
    console.error(error)
  }
}

export const savePage = async () => {
  saving.value = true
  saveMessage.value = ''
  saveError.value = ''
  const submitted = JSON.stringify(page.value)
  pageRevision++
  try {
    const res = await apiCall('api/page-settings', { method: 'PUT', body: submitted })
    const data = await (await requireOK(res)).json()
    pageRevision++
    if (JSON.stringify(page.value) === submitted) {
      setPage(data)
    } else {
      savedPageDraft = submitted
    }
    saveMessage.value = t('saved')
    setTimeout(() => { saveMessage.value = '' }, 2000)
  } catch (error) {
    saveError.value = error.message
  } finally {
    saving.value = false
  }
}

// ================= КАНАЛ МОСТ → ВЫХОДНЫЕ НОДЫ =================
export const links = ref(null) // { since, step_minutes, alert_pct, links: [{from, to, points, current}] }
export const linksRange = ref('24h')

export const fetchLinks = async () => {
  if (!token.value) return
  try {
    const res = await apiCall(`api/links?range=${linksRange.value}`)
    if (res.ok) links.value = await res.json()
  } catch (error) {
    console.error(error)
  }
}

// Текущее состояние канала до экзита (за последние 10 минут) — для Обзора
export const channelKey = (from, to) => from + '>' + to
export const channels = computed(() => new Map(
  (links.value?.links || []).map(series => [channelKey(series.from, series.to), series])
))
export const highLoss = point => point && point.loss_pct >= (links.value?.alert_pct ?? 10)

// ================= ПОКАЗАТЕЛИ СЕРВЕРОВ И ДЕЙСТВИЯ =================
export const metrics = ref(null) // { since, step_minutes, alerts, nodes: [{node, points, current, last}] }
export const fetchMetrics = async () => {
  if (!token.value) return
  try {
    const res = await apiCall(`api/metrics?range=${linksRange.value}`)
    if (res.ok) metrics.value = await res.json()
  } catch (error) {
    console.error(error)
  }
}
export const metricsOf = (ip) => metrics.value?.nodes?.find(n => n.node === ip) || null

export const nodeAction = async (node, action) => {
  if (!confirm(t('act.confirm.' + action, { name: nodeName(node) }) + (isLocalBridge(node) && action === 'reboot' ? '\n\n' + t('act.masterWarn') : ''))) return
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/action`, { method: 'POST', body: JSON.stringify({ action }) })
  if (!res.ok) {
    alert(await readError(res))
    return
  }
  await fetchNodes()
}

// ================= ДВУХФАКТОРНЫЙ ВХОД =================
export const twofa = ref(null) // { enabled, recovery_left }
export const fetchTwofa = async () => {
  if (!token.value) return
  try {
    const res = await apiCall('api/2fa')
    if (res.ok) twofa.value = await res.json()
  } catch (error) {
    console.error(error)
  }
}
export const twofaPost = async (path, body) => {
  const res = await apiCall(`api/2fa/${path}`, { method: 'POST', body: body ? JSON.stringify(body) : undefined })
  const data = await res.json().catch(() => ({}))
  if (!res.ok) throw new Error(data.error || data.message || res.statusText)
  return data
}

// ================= SSH И ТЕРМИНАЛ =================
// SSHState от агента: keys — ключ мастера стоит, keys-only — вход по паролю выключен
export const hasPanelKey = (n) => n.SSHState === 'keys' || n.SSHState === 'keys-only'
export const terminalFor = ref(null) // нода, для которой открыт терминал

export const setKeysOnly = async (node, on) => {
  if (!confirm(t(on ? 'tm.keysOnlyConfirm' : 'tm.keysOnlyOffConfirm', { name: nodeName(node) }))) return
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/ssh`, { method: 'POST', body: JSON.stringify({ keys_only: on }) })
  if (!res.ok) alert(await readError(res))
  await fetchNodes()
}

// Пропуск в терминал: свежий код 2FA → одноразовый ticket для WebSocket
export const terminalTicket = async (node, code, signal) => {
  const res = await apiCall(`api/nodes/${encodeURIComponent(node.IP)}/terminal`, { method: 'POST', body: JSON.stringify({ code }), signal })
  const data = await res.json().catch(() => ({}))
  if (res.status === 429) throw new Error(t('tooManyAttempts'))
  if (!res.ok) throw new Error(data?.error || res.statusText || t('httpError', { status: res.status }))
  if (typeof data?.ticket !== 'string' || !data.ticket) throw new Error(t('invalidResponse'))
  return data.ticket
}

export const sshKeys = ref(null) // { master, admin: [] }
export const terminalLog = ref([])
export const fetchSSHKeys = async () => {
  if (!token.value) return
  try {
    const [k, l] = await Promise.all([apiCall('api/ssh-keys'), apiCall('api/terminal/log')])
    if (k.ok) sshKeys.value = await k.json()
    if (l.ok) terminalLog.value = await l.json()
  } catch (error) {
    console.error(error)
  }
}
export const saveSSHKeys = async (text) => {
  const res = await apiCall('api/ssh-keys', { method: 'PUT', body: JSON.stringify({ admin: text }) })
  if (!res.ok) throw new Error(await readError(res))
  sshKeys.value = await res.json()
}

// ================= УВЕДОМЛЕНИЯ В TELEGRAM =================
// form — настройки; token — новый токен (пусто — оставить прежний); status — последняя отправка
export const notify = ref(null)
export const notifyMessage = ref('')
export const notifyError = ref('')
const notifyDraft = () => JSON.stringify([notify.value?.form, notify.value?.token])
let savedNotifyDraft = notifyDraft()
let notifyRevision = 0

const setNotify = (data, preserveDraft = false) => {
  if (preserveDraft && notify.value) {
    notify.value.hasToken = data.has_token
    notify.value.status = data.status
    return
  }
  notify.value = { form: data.settings, hasToken: data.has_token, token: '', status: data.status }
  savedNotifyDraft = notifyDraft()
}

export const fetchNotify = async (resetDrafts = false) => {
  if (!token.value) return
  const revision = notifyRevision
  try {
    const res = await apiCall('api/notify')
    if (!res.ok) return
    const data = await res.json()
    if (revision === notifyRevision) {
      setNotify(data, !resetDrafts && notifyDraft() !== savedNotifyDraft)
    }
  } catch (error) {
    console.error(error)
  }
}

export const saveNotify = async (clearToken = false) => {
  notifyMessage.value = ''
  notifyError.value = ''
  const n = notify.value
  const submitted = notifyDraft()
  const submittedToken = n.token
  notifyRevision++
  try {
    const res = await apiCall('api/notify', {
      method: 'PUT',
      body: JSON.stringify({ ...n.form, token: n.token.trim(), clear_token: clearToken })
    })
    const data = await (await requireOK(res)).json()
    notifyRevision++
    const editedAfterSave = notifyDraft() !== submitted
    if (editedAfterSave) {
      if (notify.value.token === submittedToken) notify.value.token = ''
      savedNotifyDraft = JSON.stringify([data.settings, ''])
    }
    setNotify(data, editedAfterSave)
  } catch (error) {
    notifyError.value = error.message
    return false
  }
  notifyMessage.value = t('saved')
  setTimeout(() => { notifyMessage.value = '' }, 2000)
  return true
}

export const testNotify = async () => {
  notifyMessage.value = ''
  notifyError.value = ''
  // Несохранённые изменения сначала сохраняем — проверяем то, что видно на экране
  if (!(await saveNotify())) return
  const res = await apiCall('api/notify/test', { method: 'POST' })
  const data = await res.json()
  if (!res.ok) {
    notifyError.value = data.error
    return
  }
  notify.value.status = data
  notifyMessage.value = t('nt.testQueued')
  // Ответ придёт после синхронизации выходной ноды — до минуты
  for (let i = 0; i < 8; i++) {
    await new Promise(r => setTimeout(r, 10000))
    await fetchNotify()
    const last = notify.value?.status?.last
    if (last && (last.sent_at || last.failed || last.error)) break
  }
}

// ================= ОБЗОР =================
const DAY = 86400000

export const overview = computed(() => {
  const u = users.value
  const now = Date.now()
  return {
    nodesOnline: nodes.value.filter(n => n.IsOnline).length,
    nodesTotal: nodes.value.length,
    usersActive: u.filter(x => x.Status === 'active' && !isExpired(x)).length,
    usersTotal: u.length,
    traffic: u.reduce((s, x) => s + used(x), 0),
    expiringSoon: u.filter(x => x.ExpiresAt && !isExpired(x) && new Date(x.ExpiresAt) - now < 7 * DAY).length,
  }
})

// Что требует внимания: ошибки нод, ожидающие обновления, пользователи у лимита
export const attention = computed(() => {
  const out = []
  for (const n of nodes.value) {
    const name = nodeName(n)
    if (!n.IsOnline) out.push({ kind: 'err', title: t('att.offline', { name }), text: t('att.offlineText', { ago: ago(n.LastSeen) }), view: 'nodes' })
    if (n.ConfigError) out.push({ kind: 'err', title: t('att.config', { name }), text: n.ConfigError, view: 'nodes' })
    if (n.UpdateError) out.push({ kind: 'err', title: t('att.update', { name }), text: n.UpdateError, view: 'nodes' })
    if (n.MieruError && routing.value?.mieru) out.push({ kind: 'err', title: t('att.mieru', { name }), text: n.MieruError, view: 'nodes' })
    const m = n.IsOnline ? metricsOf(n.IP)?.current : null
    const lim = metrics.value?.alerts
    if (m && lim) {
      if (m.disk >= lim.disk) out.push({ kind: 'err', title: t('att.disk', { name }), text: t('att.diskText', { v: m.disk }), view: 'nodes' })
      if (m.mem >= lim.mem) out.push({ kind: 'warn', title: t('att.mem', { name }), text: t('att.memText', { v: m.mem }), view: 'nodes' })
      if (m.steal >= lim.steal) out.push({ kind: 'warn', title: t('att.steal', { name }), text: t('att.stealText', { v: m.steal }), view: 'nodes' })
      if (m.retrans >= lim.retrans) out.push({ kind: 'warn', title: t('att.retrans', { name }), text: t('att.retransText', { v: m.retrans }), view: 'nodes' })
      if (m.cpu >= lim.cpu) out.push({ kind: 'warn', title: t('att.cpu', { name }), text: t('att.cpuText', { v: m.cpu }), view: 'nodes' })
    }
    if (n.Type === 'exit' && n.IsOnline) {
      for (const bridge of bridges.value) {
        const link = channels.value.get(channelKey(bridge.IP, n.IP))?.current
        if (!bridge.IsOnline || !highLoss(link)) continue
        out.push({
          kind: 'warn',
          title: t('att.link', { name: nodeName(bridge) + ' → ' + name }),
          text: t('att.linkText', { loss: link.loss_pct, ms: link.avg_ms }),
          view: 'nodes'
        })
      }
    }
    if (n.SNIError) out.push({ kind: 'warn', title: t('att.sni', { name }), text: n.SNIError, view: 'nodes' })
    if (n.WarpError && n.IsOnline) out.push({ kind: 'warn', title: t('att.warp', { name }), text: n.WarpError, view: 'nodes' })
    if (n.IsOnline && agentPending(n)) out.push({ kind: 'acc', title: t('att.agent', { name }), text: t('att.agentText'), view: 'nodes' })
  }
  for (const u of users.value) {
    if (u.Status !== 'active') continue
    const pct = quotaPct(u)
    if (isExpired(u)) out.push({ kind: 'warn', title: t('att.expired', { name: u.Name }), text: t('att.expiredText', { date: fmtDate(u.ExpiresAt) }), view: 'users', user: u })
    else if (pct !== null && pct >= 90) out.push({ kind: pct >= 100 ? 'err' : 'warn', title: t('att.quota', { name: u.Name, pct }), text: t('att.quotaText', { used: fmtGB(used(u)), total: fmtGB(u.TrafficQuota) }), view: 'users', user: u })
  }
  const rank = { err: 0, warn: 1, acc: 2 }
  return out.sort((a, b) => rank[a.kind] - rank[b.kind])
})

// Больше всего трафика — для обзора
export const topUsers = computed(() => {
  const list = [...users.value].sort((a, b) => used(b) - used(a)).slice(0, 5).filter(u => used(u) > 0)
  const max = Math.max(1, ...list.map(used))
  return list.map(u => ({ user: u, pct: quotaPct(u) ?? Math.round((used(u) / max) * 100), limited: !!u.TrafficQuota }))
})

export const loadAll = (resetDrafts = false) => {
  fetchUsers()
  fetchNodes()
  fetchSettings(resetDrafts)
  fetchPage(resetDrafts)
  fetchPreview()
  fetchNotify(resetDrafts)
  fetchLinks()
  fetchMetrics()
  fetchTwofa()
  fetchSSHKeys()
}
