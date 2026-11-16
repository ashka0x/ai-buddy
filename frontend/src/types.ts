export type Task = {
  id: string;
  title: string;
  description: string;
  done: boolean;
};

export type Message = {
  id: number;
  role: 'assistant' | 'user';
  text: string;
};

export type LeaveRequestResult = {
  request_id?: string;
  status?: string;
};
