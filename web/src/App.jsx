import { useCallback, useEffect, useRef, useState } from 'react'

// webplug embeds the token when the page is opened from 127.0.0.1; otherwise (plain `vp dev`) fall back to localStorage.
const injected = window.__TOKEN__
const TOKEN = injected && !injected.startsWith('__') ? injected : localStorage.tok || ''

class ApiError extends Error {}

async function api(method, path, body) {
  const r = await fetch(path, {
    method,
    headers: { Authorization: 'Bearer ' + TOKEN, 'content-type': 'application/json' },
    body: body ? JSON.stringify(body) : undefined,
  })
  if (r.headers.get('content-type')?.includes('image')) return r
  const j = await r.json().catch(() => ({}))
  if (!r.ok) throw new ApiError(j.error || 'Error ' + r.status)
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

function describe(a) {
  if (a.tripped) return { dot: 'bad', text: 'Stopped: ' + a.tripped, bad: true }
  if (a.logging_in) return { dot: 'warn', text: 'Checking your session, or waiting for you to log in…' }
  if (a.open) return { dot: 'ok', text: 'Running' }
  return { dot: '', text: 'Sleeping · opens on demand' }
}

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
  const shot = async () => {
    const r = await api('GET', `/v1/profiles/${a.name}/screenshot`)
    window.open(URL.createObjectURL(await r.blob()))
  }
  return (
    <div className="row">
      <span className={'dot ' + st.dot} />
      <div className="info">
        <div className="name">{a.name}</div>
        <div className={'state' + (st.bad ? ' bad' : '')}>{st.text}</div>
        <div className="meta">
          Last used {ago(a.last_used)} · {a.requests_last_minute}/{a.rate_per_min} calls in the past minute
        </div>
        {a.last_login && <div className="meta">Last login: {a.last_login}</div>}
        <div className="meta">MCP: <code>{mcp}</code></div>
      </div>
      <div className="actions">
        {!a.logging_in && (
          <button
            className={'btn' + (a.tripped ? ' primary' : '')}
            onClick={() => run(async () => {
              await api('POST', `/v1/profiles/${a.name}/login`)
              return 'Checking your session. A window opens only if you need to log in.'
            })}
          >
            {a.tripped ? 'Log in again' : 'Log in'}
          </button>
        )}
        <Menu label={'More actions for ' + a.name}>
          <button disabled={!a.open} onClick={() => run(() => api('POST', `/v1/profiles/${a.name}/close`))}>Close browser</button>
          <button disabled={!a.open} onClick={() => run(shot)}>View page screenshot</button>
          <button disabled={!a.tripped} onClick={() => run(() => api('POST', `/v1/profiles/${a.name}/reset`))}>
            Clear warning (no re-login needed)
          </button>
          <button
            className="danger"
            onClick={() => confirm(`Delete account "${a.name}" and its entire saved login session?`) && run(() => api('DELETE', `/v1/profiles/${a.name}`))}
          >
            Delete account…
          </button>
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
      return `Created ${a.name}. A window opens if you need to log in; it closes by itself when done.`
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
          ? <div className="empty">No accounts yet. Click “Add account” to log in.</div>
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
    const t = setInterval(() => { if (!document.querySelector('details.menu[open]')) load() }, 4000)
    return () => clearInterval(t)
  }, [load])

  return (
    <main>
      <header>
        <h1>webplug <small>connect the websites you're logged in to</small></h1>
      </header>
      {list?.some((c) => c.accounts.length > 0) && (
        <p className="hint">
          One address for all accounts: <code>{location.origin}/mcp</code>. Narrow it down: <code>/mcp?accounts=a,b</code>
        </p>
      )}
      {error && (
        <div className="card empty">
          Can't connect: {error}
          {!TOKEN && <div className="meta">Open this page via http://127.0.0.1:3030/ so it picks up the token.</div>}
        </div>
      )}
      {!error && list === null && <div className="card empty">Loading…</div>}
      {list?.map((c) => <Connector key={c.id} c={c} run={run} />)}
      <div id="toast" className={toast ? 'on' : ''} role="status" aria-live="polite">{toast}</div>
    </main>
  )
}
