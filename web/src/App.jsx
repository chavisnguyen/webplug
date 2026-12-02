import { useCallback, useEffect, useRef, useState } from 'react'

// Token do webplug nhúng khi mở từ 127.0.0.1; không có (chạy `vp dev` thẳng) thì lấy từ localStorage.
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
  if (!r.ok) throw new ApiError(j.error || 'Lỗi ' + r.status)
  return j
}

function ago(iso) {
  if (!iso) return 'chưa dùng'
  const s = Math.max(0, (Date.now() - new Date(iso)) / 1000)
  if (s < 60) return 'vừa xong'
  if (s < 3600) return Math.floor(s / 60) + ' phút trước'
  if (s < 86400) return Math.floor(s / 3600) + ' giờ trước'
  return Math.floor(s / 86400) + ' ngày trước'
}

function describe(a) {
  if (a.tripped) return { dot: 'bad', text: 'Đã dừng: ' + a.tripped, bad: true }
  if (a.logging_in) return { dot: 'warn', text: 'Đang chờ bạn đăng nhập trong cửa sổ trình duyệt vừa mở…' }
  if (a.open) return { dot: 'ok', text: 'Đang chạy' }
  return { dot: '', text: 'Đang nghỉ · tự mở khi có yêu cầu' }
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
          Dùng lần cuối {ago(a.last_used)} · {a.requests_last_minute}/{a.rate_per_min} lời gọi trong phút qua
        </div>
        <div className="meta">MCP: <code>{mcp}</code></div>
      </div>
      <div className="actions">
        {!a.logging_in && (
          <button
            className={'btn' + (a.tripped ? ' primary' : '')}
            onClick={() => run(async () => {
              await api('POST', `/v1/profiles/${a.name}/login`)
              return 'Đã mở cửa sổ đăng nhập. Đăng nhập xong cửa sổ sẽ tự đóng.'
            })}
          >
            {a.tripped ? 'Đăng nhập lại' : 'Đăng nhập'}
          </button>
        )}
        <Menu label={'Thêm thao tác cho ' + a.name}>
          <button disabled={!a.open} onClick={() => run(() => api('POST', `/v1/profiles/${a.name}/close`))}>Đóng trình duyệt</button>
          <button disabled={!a.open} onClick={() => run(shot)}>Xem ảnh chụp trang</button>
          <button disabled={!a.tripped} onClick={() => run(() => api('POST', `/v1/profiles/${a.name}/reset`))}>
            Bỏ cảnh báo (không cần đăng nhập lại)
          </button>
          <button
            className="danger"
            onClick={() => confirm(`Xóa tài khoản "${a.name}" và toàn bộ phiên đăng nhập của nó?`) && run(() => api('DELETE', `/v1/profiles/${a.name}`))}
          >
            Xóa tài khoản…
          </button>
        </Menu>
      </div>
    </div>
  )
}

function Connector({ c, run }) {
  const add = () => {
    const short = prompt(`Đặt tên cho tài khoản ${c.name} (ví dụ: mm, work)`)
    if (!short) return
    run(async () => {
      const a = await api('POST', `/v1/connectors/${c.id}/accounts`, { name: short })
      await api('POST', `/v1/profiles/${a.name}/login`)
      return `Đã tạo ${a.name}. Đăng nhập trong cửa sổ vừa mở, xong cửa sổ sẽ tự đóng.`
    })
  }
  const accounts = [...c.accounts].sort((x, y) => x.name.localeCompare(y.name))
  return (
    <section>
      <div className="sec-head">
        <h2>{c.name}</h2>
        <button className="btn" onClick={add}>+ Thêm tài khoản</button>
      </div>
      <div className="card">
        {accounts.length === 0
          ? <div className="empty">Chưa có tài khoản nào. Bấm “Thêm tài khoản” để đăng nhập.</div>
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

  // Chạy một thao tác rồi tải lại; lỗi hiện thành toast, không làm hỏng trang.
  const run = useCallback(async (fn) => {
    try { const msg = await fn(); if (typeof msg === 'string') say(msg) }
    catch (e) { say(e.message) }
    load()
  }, [load])

  useEffect(() => {
    load()
    // không vẽ lại khi người dùng đang mở menu, để không mất thao tác
    const t = setInterval(() => { if (!document.querySelector('details.menu[open]')) load() }, 4000)
    return () => clearInterval(t)
  }, [load])

  return (
    <main>
      <header>
        <h1>webplug <small>kết nối các trang web đã đăng nhập</small></h1>
      </header>
      {list?.some((c) => c.accounts.length > 0) && (
        <p className="hint">
          Một địa chỉ cho mọi tài khoản: <code>{location.origin}/mcp</code>. Chọn bớt: <code>/mcp?accounts=a,b</code>
        </p>
      )}
      {error && (
        <div className="card empty">
          Không kết nối được: {error}
          {!TOKEN && <div className="meta">Mở trang này qua http://127.0.0.1:3030/ để tự nhận token.</div>}
        </div>
      )}
      {!error && list === null && <div className="card empty">Đang tải…</div>}
      {list?.map((c) => <Connector key={c.id} c={c} run={run} />)}
      <div id="toast" className={toast ? 'on' : ''} role="status" aria-live="polite">{toast}</div>
    </main>
  )
}
