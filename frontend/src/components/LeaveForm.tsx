import { useEffect, useRef, useState, type FormEvent } from 'react';

type LeaveFormProps = { busy: boolean; onClose: () => void; onSubmit: (date: string) => Promise<void> };
export default function LeaveForm({ busy, onClose, onSubmit }: LeaveFormProps) {
  const [date, setDate] = useState('');
  const [error, setError] = useState('');
  const input = useRef<HTMLInputElement>(null);
  const today = new Intl.DateTimeFormat('sv-SE', { timeZone: 'Europe/Moscow' }).format(new Date());
  useEffect(() => { input.current?.focus(); }, []);
  async function submit(event: FormEvent) {
    event.preventDefault();
    if (!date || busy) return;
    setError('');
    try { await onSubmit(date); } catch (error) { setError(error instanceof Error ? error.message : 'Не удалось подготовить черновик.'); }
  }
  return <div className="modal-overlay" onKeyDown={(event) => { if (event.key === 'Escape' && !busy) onClose(); }} onMouseDown={(event) => { if (event.target === event.currentTarget && !busy) onClose(); }}>
    <div className="modal" role="dialog" aria-modal="true" aria-labelledby="leave-title">
      <div className="modal-head"><div><span className="eyebrow">КОРПОРАТИВНЫЙ СЕРВИС</span><h2 id="leave-title">Оформить отгул</h2></div>
        <button className="modal-close" disabled={busy} onClick={onClose} aria-label="Закрыть" type="button">×</button></div>
      <p className="modal-note">Выберите один день. Помощник подготовит черновик; отправка потребует отдельного подтверждения в чате.</p>
      <form onSubmit={(event) => void submit(event)}>
        <label className="field-label" htmlFor="leave-date">Дата отсутствия</label>
        <input ref={input} className="field-input" id="leave-date" type="date" min={today} value={date} onChange={(event) => setDate(event.target.value)} required disabled={busy} />
        {error && <p className="form-result form-error" role="alert">{error}</p>}
        <button className="primary-button" type="submit" disabled={busy || !date}>{busy ? 'Готовим черновик…' : 'Подготовить черновик'}</button>
      </form>
    </div>
  </div>;
}
