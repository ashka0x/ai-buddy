export type User = { id: string; role: string; team_id: string | null };
export type Conversation = { id: string; created_at: string; updated_at: string };
export type Source = { id: string; title: string; url: string | null; snippet: string; is_test_data: boolean };
export type ReplyError = { code: string; message: string; retryable: boolean };
export type Action = {
  id: string;
  kind: string;
  args: { date?: string };
  status: 'needs_confirmation' | 'running' | 'done' | 'denied' | 'failed' | 'unknown';
  result: { leave_request_id?: string; date?: string; status?: string; is_test_data?: boolean } | null;
};
export type Message = {
  id: number;
  role: 'assistant' | 'user';
  content: string;
  sources: Source[];
  error: ReplyError | null;
};
export type Reply = { reply: string; actions: Action[]; error: ReplyError | null };
