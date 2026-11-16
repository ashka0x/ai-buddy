import { useEffect, useRef, useState } from 'react';
import { exampleQuestions } from '../demoData';
import type { Message } from '../types';

type ChatProps = {
  messages: Message[];
  loading: boolean;
  apiConnected: boolean;
  onSend: (text: string) => void;
  onOpenLeave: () => void;
};

export default function Chat({ messages, loading, apiConnected, onSend, onOpenLeave }: ChatProps) {
  const [text, setText] = useState('');
  const lastMessageRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    lastMessageRef.current?.scrollIntoView({ behavior: 'smooth', block: 'end' });
  }, [messages, loading]);

  function send(textToSend: string) {
    if (!textToSend.trim() || loading) return;
    onSend(textToSend);
    setText('');
  }

  return (
    <section className="chat-section" aria-labelledby="chat-title">
      <div className="chat-header">
        <div className="assistant-logo" aria-hidden="true">✦</div>
        <div>
          <h2 id="chat-title">Спроси AI-buddy</h2>
          <p>{apiConnected ? 'Помощник подключён к API' : 'Демонстрационные ответы'}</p>
        </div>
        <span className="online-dot" aria-hidden="true" />
      </div>

      <div className="chat-messages" aria-live="polite" aria-relevant="additions">
        <div className="chat-date">Сегодня</div>
        {messages.map((message) => (
          <div className={`message-row ${message.role}`} key={message.id}>
            {message.role === 'assistant' && <span className="message-icon">✦</span>}
            <div className="bubble">{message.text}</div>
          </div>
        ))}
        {loading && (
          <div className="message-row assistant">
            <span className="message-icon">✦</span>
            <div className="bubble typing">AI-buddy печатает…</div>
          </div>
        )}
        <div ref={lastMessageRef} />
      </div>

      <div className="composer-panel">
        <div className="suggestions">
          {exampleQuestions.map((question) => (
            <button type="button" key={question} onClick={() => send(question)} disabled={loading}>{question}</button>
          ))}
        </div>
        <form className="composer" onSubmit={(event) => { event.preventDefault(); send(text); }}>
          <input aria-label="Сообщение AI-buddy" placeholder="Напиши вопрос..." value={text}
            onChange={(event) => setText(event.target.value)} disabled={loading} />
          <button type="submit" aria-label="Отправить сообщение" disabled={loading || !text.trim()}>➤</button>
        </form>
        <div className="composer-bottom">
          <span>Важное уточняй у наставника</span>
          <button type="button" className="leave-link" onClick={onOpenLeave}>＋ Оформить отгул</button>
        </div>
      </div>
    </section>
  );
}
