import type { Message, Task } from './types';

export const demoTasks: Task[] = [
  { id: 'welcome', title: 'Познакомиться с командой', description: 'Узнать, кто твой наставник и коллеги', done: true },
  { id: 'tools', title: 'Настроить рабочие инструменты', description: 'Проверить почту, календарь и доступы', done: false },
  { id: 'processes', title: 'Изучить рабочие процессы', description: 'Прочитать инструкции и правила команды', done: false },
  { id: 'first-task', title: 'Взять первую задачу', description: 'Обсудить её с наставником', done: false }
];

export const firstMessage: Message = {
  id: 1,
  role: 'assistant',
  text: 'Привет! Я AI-buddy, помогу разобраться с адаптацией, инструментами и рабочими вопросами. Что хочешь узнать?'
};

export const exampleQuestions = [
  'Что мне сделать сегодня?',
  'Как оформить отгул?',
  'К кому обратиться за доступом?'
];

export function getDemoAnswer(question: string): string {
  const text = question.toLowerCase();

  if (text.includes('отгул') || text.includes('отсутств') || text.includes('отпуск')) {
    return 'Для оформления отгула нажми кнопку «Оформить отгул». Укажи дату, а затем отправь заявку.';
  }
  if (text.includes('доступ') || text.includes('инструмент') || text.includes('почт')) {
    return 'Посмотри список своих задач. Если доступа к какому-то инструменту нет, обратись к наставнику.';
  }
  if (text.includes('наставник') || text.includes('команд')) {
    return 'В первые дни познакомься с командой и наставником. Он поможет найти инструкции и разобраться в процессах.';
  }
  if (text.includes('сегодня') || text.includes('делать') || text.includes('задач')) {
    return 'Начни с чек-листа «Мои шаги» и отмечай выполненные задачи. Если что-то непонятно, спроси наставника.';
  }

  return 'Пока это демо: я могу ответить на вопросы про первые шаги, инструменты и оформление отгула.';
}
