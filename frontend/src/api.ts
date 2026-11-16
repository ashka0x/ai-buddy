const base = (import.meta.env.VITE_API_BASE_URL || '').replace(/\/$/, '');
export const sessionKey = 'ai-buddy-session';

export class ApiError extends Error {
  constructor(public status: number, public code: string) {
    const messages: Record<number, string> = {
      400: 'Проверьте данные запроса и дату отгула.',
      401: 'Сессия истекла или неверный логин и пароль. Войдите снова.',
      403: 'У вас нет доступа к этим данным.',
      404: 'Диалог или заявка не найдены.',
      409: 'Диалог занят или срок черновика истёк. Обновите данные.',
      413: 'Сообщение слишком длинное.',
      503: 'Помощник временно недоступен. История сохранена.',
      504: 'Ответ занял слишком много времени. Обновите историю перед повтором.'
    };
    super(messages[status] || 'Не удалось выполнить запрос. Обновите данные.');
  }
}

export async function request<T>(path: string, token: string, options: RequestInit = {}): Promise<T> {
  let response: Response;
  try {
    response = await fetch(`${base}${path}`, {
      ...options,
      headers: {
        ...(options.body ? { 'Content-Type': 'application/json' } : {}),
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...options.headers
      }
    });
  } catch {
    throw new Error('Нет связи с сервером. Запрос не повторяется автоматически; обновите историю.');
  }
  if (!response.ok) {
    const body = await response.json().catch(() => ({}));
    throw new ApiError(response.status, body.error?.code || 'request_failed');
  }
  if (response.status === 204) return undefined as T;
  return response.json() as Promise<T>;
}

export function displayMessage(content: string): string {
  return /^Подтверждаю (?:действие|отправку заявки) [0-9a-f-]{36}\.?$/i.test(content.trim())
    ? 'Подтверждаю отправку заявки на отгул.' : content;
}

export function sourceHref(url: string | null): string | undefined {
  if (!url) return undefined;
  try {
    const parsed = new URL(url);
    return ['http:', 'https:'].includes(parsed.protocol) ? parsed.href : undefined;
  } catch { return undefined; }
}
