package stream

import (
	"time"
	"unicode/utf8"

	"github.com/yv1ing/SafeAgent/internal/llm/model"
)

// ReviewNow forces a pending leading-window review. It is called before a short stream commits so
// the same rules apply whether the window filled or the response ended first.
func (session *Session) ReviewNow() *model.Error { return session.reviewIfDue(true) }

// PruneUndelivered removes journal items whose frames never reached the client. A committed stream
// that fails may have held frames for a sibling tool call or content queued behind one; those items
// are not part of the response the client actually received.

func (session *Session) mayCommit() bool {
	return session.review == nil || session.reviewed || session.reviewText.Len() == 0
}

func (session *Session) reviewSettled() bool {
	return session.review == nil || session.reviewed
}

func (session *Session) reviewPending() bool {
	return session.review != nil && !session.reviewed && session.reviewText.Len() > 0
}

func (session *Session) reviewIfDue(force bool) *model.Error {
	if !session.reviewPending() {
		return nil
	}
	if !force && session.reviewText.Len() < session.reviewBytes &&
		time.Since(session.reviewStarted) < session.reviewTimeout {
		return nil
	}
	input := ReviewInput{
		Text:      session.reviewText.String(),
		Items:     len(session.journal.Items()),
		ToolCalls: session.toolItems,
	}
	session.reviewed = true
	if failure := session.review(input); failure != nil {
		return failure
	}
	session.firstToken()
	session.commit()
	return nil
}

func (session *Session) accumulateReview(text string) {
	if session.review == nil || session.reviewed || text == "" {
		return
	}
	remaining := session.reviewBytes - session.reviewText.Len()
	if remaining <= 0 {
		return
	}
	text = truncateReview(text, remaining)
	if text == "" {
		return
	}
	if session.reviewStarted.IsZero() {
		session.reviewStarted = time.Now()
	}
	session.reviewText.WriteString(text)
}

// truncateReview clips to a contiguous rune-boundary prefix. When the limit falls inside a rune,
// the whole rune is kept so later deltas append directly after it.
func truncateReview(text string, limit int) string {
	if limit <= 0 {
		return ""
	}
	if len(text) <= limit {
		return text
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	if cut == 0 {
		_, size := utf8.DecodeRuneInString(text)
		return text[:size]
	}
	if cut < limit {
		_, size := utf8.DecodeRuneInString(text[cut:])
		return text[:cut+size]
	}
	return text[:cut]
}
