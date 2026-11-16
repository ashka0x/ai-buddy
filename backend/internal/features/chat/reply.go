package chat

import "github.com/ashka0x/ai-buddy/backend/internal/agentclient"

func storedReply(response agentclient.Response) AssistantReply {
	reply := AssistantReply{
		RequestID: response.RequestID,
		Content:   response.Reply,
		Sources:   make([]Source, 0, len(response.Sources)),
	}
	for _, source := range response.Sources {
		reply.Sources = append(reply.Sources, Source{
			ID: source.ID, Title: source.Title, URL: source.URL,
			Snippet: source.Snippet, IsTestData: source.IsTestData,
		})
	}
	if response.Error != nil {
		reply.Error = &ReplyError{
			Code:      response.Error.Code,
			Message:   response.Error.Message,
			Retryable: response.Error.Retryable,
		}
	}
	return reply
}
