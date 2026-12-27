package store

import (
	"context"
	"time"

	"github.com/FNXDOOM/vitae/backend/internal/randomid"
)

// CleanGeneratedText uses the established unit/bullet cleanup rules.
func CleanGeneratedText(id, text string) string {
	return cleanUnitText(id, text)
}

// RecordAIUsage stores token counts only, never prompts or answers. Failure is
// returned to the caller; it deliberately cannot rewind a provider boundary.
func (s *Store) RecordAIUsage(ctx context.Context, task, provider, model string, input, output *int, now time.Time) error {
	id, err := randomid.New("usage_")
	if err != nil {
		return err
	}
	var inputAny, outputAny any
	if input != nil {
		inputAny = *input
	}
	if output != nil {
		outputAny = *output
	}
	_, err = s.db.ExecContext(ctx, s.rebind(`INSERT INTO "AiUsage" (id,task,provider,model,"inputTokens","outputTokens","createdAt")
		VALUES (?,?,?,?,?,?,?)`), id, task, provider, model, inputAny, outputAny, timestampArg(s.dialect, now))
	return err
}
