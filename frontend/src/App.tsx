import { useEffect, useRef, useState, type FormEvent } from 'react';
import Chat from './components/Chat';
import LeaveForm from './components/LeaveForm';
import { ApiError, request, sessionKey } from './api';
import type { Action, Conversation, Message, Reply, User } from './types';

const selectedKey = (userID: string) => `ai-buddy-dialog-${userID}`;
const attemptKey = (id: string) => `ai-buddy-confirm-${id}`;

export default function App() {
  const [token, setToken] = useState(() => sessionStorage.getItem(sessionKey) || '');
  const [user, setUser] = useState<User | null>(null);
  const [login, setLogin] = useState('intern1');
  const [password, setPassword] = useState('');
  const [conversations, setConversations] = useState<Conversation[]>([]);
  const [selected, setSelected] = useState('');
  const [messages, setMessages] = useState<Message[]>([]);
  const [actions, setActions] = useState<Action[]>([]);
  const [busy, setBusy] = useState(Boolean(token));
  const locked = useRef(Boolean(token));
  const [notice, setNotice] = useState('');
  const [showLeaveForm, setShowLeaveForm] = useState(false);

  function clearSession() {
    sessionStorage.removeItem(sessionKey);
    setToken(''); setUser(null); setConversations([]); setSelected('');
    setMessages([]); setActions([]); setShowLeaveForm(false);
  }

  function report(error: unknown) {
    if (error instanceof ApiError && error.status === 401) clearSession();
    setNotice(error instanceof Error ? error.message : 'Не удалось выполнить запрос.');
  }

  async function run(work: () => Promise<void>) {
    if (locked.current) return;
    locked.current = true; setBusy(true); setNotice('');
    try { await work(); } catch (error) { report(error); }
    finally { locked.current = false; setBusy(false); }
  }

  async function readDialog(id: string, authToken = token) {
    const [history, cards] = await Promise.all([
      request<{ messages: Message[] }>(`/api/conversations/${id}/messages`, authToken),
      request<{ actions: Action[] }>(`/api/conversations/${id}/actions`, authToken)
    ]);
    setMessages(history.messages); setActions(cards.actions);
  }

  useEffect(() => {
    if (!token) return;
    let cancelled = false;
    locked.current = true; setBusy(true);
    async function restore() {
      try {
        const me = await request<User>('/api/auth/me', token);
        const list = await request<{ conversations: Conversation[] }>('/api/conversations', token);
        const saved = sessionStorage.getItem(selectedKey(me.id));
        const id = list.conversations.find((item) => item.id === saved)?.id || list.conversations[0]?.id || '';
        const data = id ? await Promise.all([
          request<{ messages: Message[] }>(`/api/conversations/${id}/messages`, token),
          request<{ actions: Action[] }>(`/api/conversations/${id}/actions`, token)
        ]) : null;
        if (cancelled) return;
        setUser(me); setConversations(list.conversations); setSelected(id);
        setMessages(data?.[0].messages || []); setActions(data?.[1].actions || []);
      } catch (error) { if (!cancelled) report(error); }
      finally { if (!cancelled) { locked.current = false; setBusy(false); } }
    }
    void restore();
    return () => { cancelled = true; };
  }, [token]);

  async function signIn(event: FormEvent) {
    event.preventDefault();
    await run(async () => {
      const result = await request<{ access_token: string }>('/api/auth/login', '', {
        method: 'POST', body: JSON.stringify({ login, password })
      });
      sessionStorage.setItem(sessionKey, result.access_token);
      setPassword(''); setToken(result.access_token);
    });
  }

  async function refresh(id = selected) {
    if (id) await readDialog(id);
    const list = await request<{ conversations: Conversation[] }>('/api/conversations', token);
    setConversations(list.conversations);
  }

  async function createDialog() {
    const dialog = await request<Conversation>('/api/conversations', token, { method: 'POST' });
    setConversations((current) => [dialog, ...current]);
    setSelected(dialog.id); setMessages([]); setActions([]);
    if (user) sessionStorage.setItem(selectedKey(user.id), dialog.id);
    return dialog.id;
  }

  async function selectDialog(id: string) {
    await run(async () => {
      await readDialog(id); setSelected(id);
      if (user) sessionStorage.setItem(selectedKey(user.id), id);
    });
  }

  async function postMessage(text: string) {
    const id = selected || await createDialog();
    const reply = await request<Reply>(`/api/conversations/${id}/messages`, token, {
      method: 'POST', body: JSON.stringify({ message: text })
    });
    await refresh(id);
    if (reply.error) setNotice('Помощник сообщил об ошибке. Проверьте ответ и обновите статус заявки перед повтором.');
  }

  async function prepareLeave(date: string) {
    // Форма создаёт черновик через агента; отправка требует отдельного подтверждения.
    if (locked.current) throw new Error('Дождитесь завершения текущего запроса.');
    locked.current = true; setBusy(true); setNotice('');
    try {
      await postMessage(`Хочу отгул на ${date}`);
      setShowLeaveForm(false);
    } catch (error) { report(error); throw error; }
    finally { locked.current = false; setBusy(false); }
  }

  async function confirm(action: Action) {
    if (sessionStorage.getItem(attemptKey(action.id))) return;
    await run(async () => {
      sessionStorage.setItem(attemptKey(action.id), 'sent');
      try {
        const reply = await request<Reply>(`/api/actions/${action.id}/confirm`, token, { method: 'POST' });
        if (reply.error) setNotice('Не удалось завершить отправку. Обновите статус; не создавайте повторную заявку.');
      } finally {
        await refresh();
      }
    });
  }

  const header = <header className="topbar">
    <div className="brand"><span className="brand-icon" aria-hidden="true">✦</span>
      <div><strong>AI-buddy</strong><small>Твой помощник на стажировке</small></div></div>
    <div className="topbar-right"><span className="demo-badge">Учебный прототип</span>
      {user && <button className="quiet-button" disabled={busy} onClick={() => void run(async () => {
        await request<void>('/api/auth/logout', token, { method: 'POST' }); clearSession();
      })}>Выйти</button>}</div>
  </header>;

  if (!user) return <div className="app-shell">{header}<main className="login-layout">
    <section className="login-card">
      <span className="eyebrow">ТВОЙ ПОМОЩНИК РЯДОМ</span><h1>Добро пожаловать</h1>
      <p>Найди нужную инструкцию и оформи отгул в одном диалоге.</p>
      <form onSubmit={(event) => void signIn(event)}>
        <label className="field-label" htmlFor="login">Логин</label>
        <input className="field-input" id="login" autoComplete="username" value={login} onChange={(e) => setLogin(e.target.value)} required disabled={busy} />
        <label className="field-label" htmlFor="password">Пароль</label>
        <input className="field-input" id="password" type="password" autoComplete="current-password" value={password} onChange={(e) => setPassword(e.target.value)} required disabled={busy} />
        <button className="primary-button" disabled={busy}>{busy ? 'Подключаемся…' : 'Войти'}</button>
      </form>
      {notice && <p className="notice" role="alert">{notice}</p>}
      <details><summary>Тестовые аккаунты</summary><p>intern1 / intern-one-demo<br />intern2 / intern-two-demo</p></details>
      <p className="muted">Синтетические данные. Это не корпоративный сервис Авито.</p>
    </section></main></div>;

  return <div className="app-shell">{header}
    <main className="main-grid">
      <aside className="sidebar">
        <div className="intro-card"><span className="eyebrow">ТВОЯ АДАПТАЦИЯ</span>
          <h1>Привет, стажёр!</h1><p>Команда: {user.team_id || 'не указана'}. Найдём инструкцию и разберёмся с рабочими вопросами.</p></div>
        <section className="tasks-section" aria-labelledby="dialogs-title">
          <div className="section-heading"><h2 id="dialogs-title">Мои диалоги</h2><span className="counter">{conversations.length}</span></div>
          <button className="primary-button" disabled={busy} onClick={() => void run(async () => { await createDialog(); })}>＋ Новый диалог</button>
          <div className="dialog-list">{conversations.map((item, index) => <button className={`dialog-button ${selected === item.id ? 'active' : ''}`} key={item.id} aria-pressed={selected === item.id} disabled={busy} onClick={() => void selectDialog(item.id)}>
            <strong>Диалог {conversations.length - index}</strong><small>{new Date(item.created_at).toLocaleString('ru-RU')}</small>
          </button>)}</div>
        </section>
        <div className="next-card"><span className="next-icon">↗</span><div><strong>Начни с вопроса</strong><p>«Как настроить avito-cli?» или «Хочу отгул». История и заявки сохраняются на сервере.</p></div></div>
      </aside>
      <div className="chat-column">
        {notice && <p className="notice" role="alert">{notice}</p>}
        <Chat messages={messages} actions={actions} loading={busy} onSend={(text) => void run(() => postMessage(text))}
          onConfirm={(action) => void confirm(action)} wasAttempted={(id) => Boolean(sessionStorage.getItem(attemptKey(id)))}
          onRefresh={() => void run(() => refresh())} onOpenLeave={() => setShowLeaveForm(true)} />
      </div>
    </main>
    <footer className="footer">Учебный прототип · синтетические материалы и корпоративные операции · не регламент Авито</footer>
    {showLeaveForm && <LeaveForm busy={busy} onClose={() => setShowLeaveForm(false)} onSubmit={prepareLeave} />}
  </div>;
}
