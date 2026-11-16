import { useState, type FormEvent } from 'react';

type LeaveFormProps = {
  apiConnected: boolean;
  onClose: () => void;
  onSubmit: (date: string, reason: string) => Promise<string>;
};

export default function LeaveForm({ apiConnected, onClose, onSubmit }: LeaveFormProps) {
  const [date, setDate] = useState('');
  const [reason, setReason] = useState('');
  const [loading, setLoading] = useState(false);
  const [result, setResult] = useState('');
  const [hasError, setHasError] = useState(false);

  async function sendRequest(event: FormEvent<HTMLFormElement>) {
    event.preventDefault();
    if (!date || loading) return;

    setLoading(true);
    setResult('');
    setHasError(false);
    try {
      const message = await onSubmit(date, reason);
      setResult(message);
    } catch {
      setHasError(true);
      setResult('Не получилось отправить заявку. Проверь соединение с API.');
    } finally {
      setLoading(false);
    }
  }

  return (
    <div className="modal-overlay" onMouseDown={(event) => {
      if (event.target === event.currentTarget) onClose();
    }}>
      <div className="modal" role="dialog" aria-modal="true" aria-labelledby="leave-title">
        <div className="modal-head">
          <div><span className="eyebrow">КОРПОРАТИВНЫЙ СЕРВИС</span><h2 id="leave-title">Оформить отгул</h2></div>
          <button className="modal-close" onClick={onClose} aria-label="Закрыть" type="button">×</button>
        </div>
        <p className="modal-note">
          {apiConnected ? 'Запрос будет отправлен в подключённый API.' : 'Это демо. Заявка не попадёт в настоящий корпоративный сервис'}
        </p>
        <form onSubmit={sendRequest}>
          <label className="field-label" htmlFor="leave-date">Дата отсутствия</label>
          <input className="field-input" id="leave-date" type="date" value={date}
            onChange={(event) => setDate(event.target.value)} required />
          <label className="field-label" htmlFor="leave-reason">Комментарий (необязательно)</label>
          <textarea className="field-input field-textarea" id="leave-reason" rows={3} maxLength={300}
            placeholder="Причина отсутствия" value={reason} onChange={(event) => setReason(event.target.value)} />
          {result && <p className={`form-result ${hasError ? 'form-error' : ''}`} role="status">{result}</p>}
          <button className="primary-button" type="submit" disabled={loading || !date}>
            {loading ? 'Отправляем…' : 'Отправить заявку'}
          </button>
        </form>
      </div>
    </div>
  );
}
