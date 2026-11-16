import { useEffect, useState } from 'react';
import Chat from './components/Chat';
import Checklist from './components/Checklist';
import LeaveForm from './components/LeaveForm';
import { demoTasks, firstMessage, getDemoAnswer } from './demoData';
import type { LeaveRequestResult, Message, Task } from './types';

const apiUrl = (import.meta.env.VITE_API_BASE_URL || '').replace(/\/$/, '');
const userId = 'intern-demo-01';

function getSavedTasks(): Task[] {
  try {
    const saved = localStorage.getItem('ai-buddy-tasks');
    return saved ? JSON.parse(saved) as Task[] : demoTasks;
  } catch {
    return demoTasks;
  }
}

async function request(path: string, options?: RequestInit) {
  const response = await fetch(`${apiUrl}${path}`, {
    ...options,
    headers: { 'Content-Type': 'application/json', ...options?.headers }
  });
  if (!response.ok) throw new Error(`Ошибка сервера: ${response.status}`);
  return response.json();
}

export default function App() {
  const [tasks, setTasks] = useState<Task[]>(getSavedTasks);
  const [messages, setMessages] = useState<Message[]>([firstMessage]);
  const [chatLoading, setChatLoading] = useState(false);
  const [notice, setNotice] = useState('');
  const [showLeaveForm, setShowLeaveForm] = useState(false);

  useEffect(() => {
    if (apiUrl) return;
    localStorage.setItem('ai-buddy-tasks', JSON.stringify(tasks));
  }, [tasks]);

  useEffect(() => {
    if (!apiUrl) return;
    request(`/api/onboarding?user_id=${encodeURIComponent(userId)}`)
      .then((data) => {
        if (Array.isArray(data.tasks)) setTasks(data.tasks);
      })
      .catch(() => setNotice('Не получилось загрузить задачи с сервера. Показаны тестовые данные.'));
  }, []);

  async function changeTask(task: Task) {
    const newDone = !task.done;
    setNotice('');
    setTasks((current) => current.map((item) =>
      item.id === task.id ? { ...item, done: newDone } : item
    ));

    if (!apiUrl) return;
    try {
      await request(`/api/onboarding/tasks/${encodeURIComponent(task.id)}`, {
        method: 'PATCH',
        body: JSON.stringify({ user_id: userId, done: newDone })
      });
    } catch {
      setTasks((current) => current.map((item) =>
        item.id === task.id ? { ...item, done: task.done } : item
      ));
      setNotice('Не удалось сохранить задачу на сервере.');
    }
  }

  async function sendMessage(text: string) {
    if (chatLoading || !text.trim()) return;

    setMessages((current) => [...current, { id: Date.now(), role: 'user', text }]);
    setChatLoading(true);

    try {
      let answer = getDemoAnswer(text);
      if (apiUrl) {
        const data = await request('/api/chat', {
          method: 'POST',
          body: JSON.stringify({ user_id: userId, message: text })
        });
        answer = data.reply || 'Пустой ответ от сервера.';
      }
      setMessages((current) => [...current, { id: Date.now() + 1, role: 'assistant', text: answer }]);
    } catch {
      setMessages((current) => [...current, {
        id: Date.now() + 1, role: 'assistant', text: 'Ошибка соединения. Попробуй ещё раз.'
      }]);
    } finally {
      setChatLoading(false);
    }
  }

  async function createLeaveRequest(date: string, reason: string): Promise<string> {
    let result: LeaveRequestResult;
    if (apiUrl) {
      result = await request('/api/leave-request', {
        method: 'POST',
        body: JSON.stringify({ user_id: userId, date, reason })
      });
    } else {
      result = { request_id: `DEMO-${Math.floor(Math.random() * 90000 + 10000)}`, status: 'submitted' };
    }

    const message = `Заявка ${result.request_id || ''} создана. Статус: ${result.status || 'отправлена'}${apiUrl ? '' : ' (демо)'}.`;
    setMessages((current) => [...current, {
      id: Date.now(), role: 'assistant', text: `${message} Дата: ${date}.`
    }]);
    return message;
  }

  return (
    <div className="app-shell">
      <header className="topbar">
        <div className="brand">
          <span className="brand-icon" aria-hidden="true">✦</span>
          <div><strong>AI-buddy</strong><small>Твой помощник на стажировке</small></div>
        </div>
        <div className="topbar-right">
          <span className="demo-badge">{apiUrl ? 'API подключён' : 'Демо-режим'}</span>
          <span className="avatar" aria-label="Тестовый профиль">С</span>
        </div>
      </header>

      <main className="main-grid">
        <Checklist tasks={tasks} notice={notice} onToggle={changeTask} />
        <Chat messages={messages} loading={chatLoading} apiConnected={Boolean(apiUrl)}
          onSend={sendMessage} onOpenLeave={() => setShowLeaveForm(true)} />
      </main>

      <footer className="footer">Авито</footer>

      {showLeaveForm && (
        <LeaveForm apiConnected={Boolean(apiUrl)} onClose={() => setShowLeaveForm(false)}
          onSubmit={createLeaveRequest} />
      )}
    </div>
  );
}
