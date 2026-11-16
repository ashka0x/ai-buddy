import type { Task } from '../types';

type ChecklistProps = {
  tasks: Task[];
  notice: string;
  onToggle: (task: Task) => void;
};

export default function Checklist({ tasks, notice, onToggle }: ChecklistProps) {
  const finished = tasks.filter((task) => task.done).length;
  const progress = tasks.length ? Math.round(finished / tasks.length * 100) : 0;
  const nextTask = tasks.find((task) => !task.done);

  return (
    <section className="sidebar" aria-labelledby="welcome">
      <div className="intro-card">
        <span className="eyebrow">ТВОЯ АДАПТАЦИЯ</span>
        <h1 id="welcome">Привет, стажёр!</h1>
        <p>Разберёмся с первыми шагами вместе</p>
        <div className="progress-head"><strong>Твой прогресс</strong><span>{progress}%</span></div>
        <div className="progress-track" role="progressbar" aria-valuemin={0} aria-valuemax={100} aria-valuenow={progress}>
          <div style={{ width: `${progress}%` }} />
        </div>
        <p className="progress-caption">Выполнено {finished} из {tasks.length} шагов</p>
      </div>

      <div className="tasks-section">
        <div className="section-heading"><h2>Мои шаги</h2><span className="counter">{finished}/{tasks.length}</span></div>
        <div className="tasks-list">
          {tasks.map((task) => (
            <label className={`task ${task.done ? 'task-done' : ''}`} key={task.id}>
              <input type="checkbox" checked={task.done} onChange={() => onToggle(task)} aria-label={task.title} />
              <span className="custom-check" aria-hidden="true">✓</span>
              <span><strong>{task.title}</strong><small>{task.description}</small></span>
            </label>
          ))}
        </div>
      </div>

      <div className="next-card">
        <span className="next-icon">↗</span>
        <div>
          <strong>{nextTask ? 'Следующий шаг' : 'Все шаги выполнены'}</strong>
          <p>{nextTask ? nextTask.title : 'Отличная работа! Можно переходить к рабочим задачам'}</p>
        </div>
      </div>
      {notice && <p className="notice" role="alert">{notice}</p>}
    </section>
  );
}
