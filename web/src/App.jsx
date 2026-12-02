import { useCallback, useEffect, useRef, useState } from 'react'

// webplug embeds the token when the page is opened from 127.0.0.1; otherwise (plain `vp dev`) fall back to localStorage.
const injected = window.__TOKEN__
const TOKEN = injected && !injected.startsWith('__') ? injected : localStorage.tok || ''

async function api(method, path, body) {
  const r = await fetch(path, {
    method,
    headers: { Authorization: 'Bearer ' + TOKEN, 'content-type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  })
  if (r.headers.get('content-type')?.includes('image')) return r
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new Error(j.error || 'Error ' + r.status)
  return j
}

function ago(iso) {
  if (!iso) return 'never'
  const s = Math.max(0, (Date.now() - new Date(iso)) / 1000)
  if (s < 60) return 'just now'
  if (s < 3600) return Math.floor(s / 60) + ' min ago'
  if (s < 86400) return Math.floor(s / 3600) + ' h ago'
  return Math.floor(s / 86400) + ' d ago'
}

// What the row says, and whether the user needs to do something (action = the button to show).
function describe(a) {
  if (a.tripped) return { dot: 'bad', text: 'Stopped: ' + a.tripped, action: 'Log in again', bad: true }
  if (a.logging_in || a.session === 'checking') return { dot: 'warn', text: 'Checking your session…' }
  if (a.session === 'logged_in') return { dot: 'ok', text: a.open ? 'Logged in · browser open' : 'Logged in' }
  if (a.session === 'logged_out') return { dot: 'bad', text: 'Not logged in', action: 'Log in', bad: true }
  return { dot: '', text: 'Not checked yet', action: 'Log in' }
}

// A failed or abandoned login attempt is worth showing; a successful one is already obvious from the status.
const loginProblem = (a) => a.last_login && !['logged in', 'already logged in'].includes(a.last_login) ? a.last_login : ''

function Menu({ label, children }) {
  const ref = useRef(null)
  useEffect(() => {
    const close = (e) => { if (ref.current?.open && !ref.current.contains(e.target)) ref.current.open = false }
    document.addEventListener('click', close)
    return () => document.removeEventListener('click', close)
  }, [])
  return (
    <details className="menu" ref={ref}>
      <summary aria-label={label}>⋯</summary>
      <div className="pop" onClick={() => (ref.current.open = false)}>{children}</div>
    </details>
  )
}

function Account({ a, run }) {
  const st = describe(a)
  const mcp = location.origin + a.mcp
  const writable = a.mode === 'read_write'
  const post = (path, body) => () => run(() => api('POST', `/v1/profiles/${a.name}/${path}`, body))
  const logIn = () => run(async () => {
    await api('POST', `/v1/profiles/${a.name}/login`)
    return 'Checking your session. A window opens only if you need to log in.'
  })
  const shot = async () => window.open(URL.createObjectURL(await (await api('GET', `/v1/profiles/${a.name}/screenshot`)).blob()))
  const remove = () => confirm(`Delete account "${a.name}" and its saved login?`) && run(() => api('DELETE', `/v1/profiles/${a.name}`))
  const problem = loginProblem(a)

  return (
    <div className="row">
      <span className={'dot ' + st.dot} />
      <div className="info">
        <div className="name">
          {a.name}
          <span className={'badge' + (writable ? ' write' : '')}>{writable ? 'Read/Write' : 'Read-only'}</span>
        </div>
        <div className={'state' + (st.bad ? ' bad' : '')}>{st.text}</div>
        {problem && <div className="meta">Last login attempt: {problem}</div>}
        <div className="meta">Last used {ago(a.last_used)}</div>
      </div>
      <div className="actions">
        {st.action && !a.logging_in && (
          <button className="btn primary" onClick={logIn}>{st.action}</button>
        )}
        <Menu label={'More actions for ' + a.name}>
          {!st.action && <button disabled={a.logging_in} onClick={logIn}>Log in again</button>}
          <button disabled={a.logging_in} onClick={post('check')}>Check session</button>
          <button onClick={post('mode', { mode: writable ? 'read_only' : 'read_write' })}>
            {writable ? 'Switch to read-only' : 'Allow write access'}
          </button>
          <button onClick={() => run(async () => { await navigator.clipboard.writeText(mcp); return 'Copied ' + mcp })}>Copy MCP address</button>
          <button disabled={!a.open} onClick={post('close')}>Close browser</button>
          <button disabled={!a.open} onClick={() => run(shot)}>View page screenshot</button>
          <button disabled={!a.tripped} onClick={post('reset')}>Clear warning</button>
          <button className="danger" onClick={remove}>Delete account…</button>
        </Menu>
      </div>
    </div>
  )
}

function Connector({ c, run }) {
  const add = () => {
    const short = prompt(`Name this ${c.name} account (e.g. mm, work)`)
    if (!short) return
    run(async () => {
      const a = await api('POST', `/v1/connectors/${c.id}/accounts`, { name: short })
      await api('POST', `/v1/profiles/${a.name}/login`)
      return `Created ${a.name}. A window opens if you need to log in.`
    })
  }
  const accounts = [...c.accounts].sort((x, y) => x.name.localeCompare(y.name))
  return (
    <section>
      <div className="sec-head">
        <h2>{c.name}</h2>
        <button className="btn" onClick={add}>+ Add account</button>
      </div>
      <div className="card">
        {accounts.length === 0
          ? <div className="empty">No accounts yet.</div>
          : accounts.map((a) => <Account key={a.name} a={a} run={run} />)}
      </div>
    </section>
  )
}

export default function App() {
  const [list, setList] = useState(null)
  const [error, setError] = useState('')
  const [toast, setToast] = useState('')
  const timer = useRef()

  const say = (m) => { setToast(m); clearTimeout(timer.current); timer.current = setTimeout(() => setToast(''), 4500) }

  const load = useCallback(async () => {
    try { setList(await api('GET', '/v1/connectors')); setError('') }
    catch (e) { setError(e.message) }
  }, [])

  // Run an operation, then reload; errors show as a toast and never break the page.
  const run = useCallback(async (fn) => {
    try { const msg = await fn(); if (typeof msg === 'string') say(msg) }
    catch (e) { say(e.message) }
    load()
  }, [load])

  useEffect(() => {
    load()
    // don't redraw while a menu is open, so the user's action isn't lost
    const t = setInterval(() => { if (!document.querySelector('details.menu[open]')) load() }, 3000)
    return () => clearInterval(t)
  }, [load])

  const all = location.origin + '/mcp'
  const hasAccounts = list?.some((c) => c.accounts.length > 0)

  return (
    <main>
      <header>
        <h1>webplug</h1>
        {hasAccounts && (
          <button className="link" title="Copy" onClick={() => navigator.clipboard.writeText(all).then(() => say('Copied ' + all))}>
            MCP Router: <code>{all}</code>
          </button>
        )}
      </header>
      {error && <div className="card empty">Can't connect: {error}</div>}
      {!error && list === null && <div className="card empty">Loading…</div>}
      {list?.map((c) => <Connector key={c.id} c={c} run={run} />)}
      <div id="toast" className={toast ? 'on' : ''} role="status" aria-live="polite">{toast}</div>
    </main>
  )
}
