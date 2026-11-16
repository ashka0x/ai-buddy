import { useEffect, useRef, useState } from 'react';
import { displayMessage, sourceHref } from '../api';
import type { Action, Message } from '../types';

type ChatProps = {
  messages: Message[]; actions: Action[]; loading: boolean;
  onSend: (text: string) => void; onOpenLeave: () => void;
  onConfirm: (action: Action) => void; onRefresh: () => void;
  wasAttempted: (id: string) => boolean;
};
const examples = ['Как настроить avito-cli?', 'Хочу отгул', 'Кто я?'];
const statuses: Record<Action['status'], string> = {
  needs_confirmation: 'Ожидает подтверждения', running: 'Заявка обрабатывается',
  done: 'Заявка отправлена', denied: 'Нет разрешения на отправку',
  failed: 'Не удалось отправить', unknown: 'Результат требует проверки'
};

export default function Chat({ messages, actions, loading, onSend, onOpenLeave, onConfirm, onRefresh, wasAttempted }: ChatProps) {
  const [text, setText] = useState('');
  const end = useRef<HTMLDivElement>(null);
  useEffect(() => { end.current?.scrollIntoView({ behavior: 'smooth', block: 'nearest' }); }, [messages, actions, loading]);
  function send(value: string) {
    if (!value.trim() || loading) return;
    onSend(value.trim()); setText('');
  }
  return <section className="chat-section" aria-labelledby="chat-title">
    <div className="chat-header"><div className="assistant-logo" aria-hidden="true">✦</div>
      <div><h2 id="chat-title">Спроси AI-buddy</h2><p>Ответы по базе знаний и твои заявки</p></div>
      <button className="quiet-button refresh-button" onClick={onRefresh} disabled={loading}>Обновить</button></div>
    <div className="chat-messages" aria-live="polite" aria-relevant="additions">
      {!messages.length && <p className="empty-chat">Привет! Я помогу найти инструкцию или оформить отгул. С чего начнём?</p>}
      {messages.map((message) => <div className={`message-row ${message.role}`} key={message.id}>
        {message.role === 'assistant' && <span className="message-icon" aria-hidden="true">✦</span>}
        <div className="message-content"><div className="bubble">{displayMessage(message.content)}</div>
          {message.error && <p className="message-error">Помощник не смог завершить запрос. Проверьте статус заявки перед повтором.</p>}
          {message.sources?.length > 0 && <details className="sources"><summary>Источники ({message.sources.length})</summary>
            {message.sources.map((source, index) => <div className="source" key={`${source.id}-${index}`}>
              {sourceHref(source.url) ? <a href={sourceHref(source.url)} target="_blank" rel="noopener noreferrer">{source.title}</a> : <strong>{source.title}</strong>}
              <p>{source.snippet}</p>{source.is_test_data && <small>Тестовый материал</small>}
            </div>)}</details>}
        </div></div>)}
      {actions.map((action) => <article className={`action-card action-${action.status}`} key={action.id} aria-label="Заявка на отгул">
        <span className="eyebrow">ОТГУЛ НА ОДИН ДЕНЬ</span><h3>{statuses[action.status]}</h3>
        <p>Дата: <strong>{action.args.date}</strong></p>
        {action.status === 'needs_confirmation' && <>
          <p>Черновик ещё не отправлен. Подтвердите отправку; черновик действует 15 минут.</p>
          {!wasAttempted(action.id) ? <button className="primary-button" disabled={loading} onClick={() => onConfirm(action)}>Подтвердить отправку</button>
            : <p className="message-error">Подтверждение уже отправлялось. Обновите статус; повторная отправка отключена.</p>}
        </>}
        {action.result?.leave_request_id && <p className="request-number">Номер: {action.result.leave_request_id}</p>}
        {action.status === 'done' && <p>Заявка отправлена. Это ещё не одобрение отгула.</p>}
        {['running', 'unknown'].includes(action.status) && <p>Обновите статус. Если он не изменился, нужна ручная проверка; не создавайте повторную заявку.</p>}
        {action.status === 'failed' && <p>Проверьте сохранённый результат перед созданием новой заявки.</p>}
        <small>Тестовый корпоративный сервис</small>
      </article>)}
      {loading && <p className="typing" role="status">AI-buddy обрабатывает запрос…</p>}
      <div ref={end} />
    </div>
    <div className="composer-panel"><div className="suggestions">{examples.map((value) => <button type="button" key={value} disabled={loading} onClick={() => send(value)}>{value}</button>)}</div>
      <form className="composer" onSubmit={(event) => { event.preventDefault(); send(text); }}>
        <input aria-label="Сообщение AI-buddy" placeholder="Напиши вопрос..." maxLength={10000} value={text} onChange={(event) => setText(event.target.value)} disabled={loading} />
        <button type="submit" aria-label="Отправить сообщение" disabled={loading || !text.trim()}>➤</button>
      </form>
      <div className="composer-bottom"><span>Важное уточняй у наставника</span><button type="button" className="leave-link" onClick={onOpenLeave} disabled={loading}>＋ Оформить отгул</button></div>
    </div>
  </section>;
}
