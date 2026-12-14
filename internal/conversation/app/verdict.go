package app

import (
	"context"
	"encoding/json"

	"closerai/internal/conversation/domain"
	"closerai/internal/kernel"
	"github.com/google/uuid"
)

// VerdictHistory returns the complete, chronological closed transcript through
// the context's own repository. It never silently truncates a verdict input.
func (s *Service) VerdictHistory(ctx context.Context, tenant, id uuid.UUID) (string, error) {
	conv, err := s.repo.GetConversation(ctx, tenant, id)
	if err != nil {
		return "", err
	}
	if conv.Status != kernel.StatusClosed {
		return "", domain.ErrConflict
	}
	type entry struct {
		Sender kernel.Sender `json:"sender"`
		Text   string        `json:"text"`
	}
	var all []entry
	var before int64
	size := 0
	for {
		page, err := s.repo.ListMessages(ctx, tenant, id, before, 100)
		if err != nil {
			return "", err
		}
		for i := len(page) - 1; i >= 0; i-- {
			m := page[i]
			all = append(all, entry{m.Sender, m.Text})
			size += len(m.Text)
			if size > 96000 {
				return "", kernel.ErrTranscriptTooLarge
			}
		}
		if len(page) < 100 {
			break
		}
		before = page[0].ID
	}
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	raw, err := json.Marshal(all)
	if len(raw) > 96000 {
		return "", kernel.ErrTranscriptTooLarge
	}
	return string(raw), err
}
