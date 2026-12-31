package apitypes

import "time"

// PromptQuestionJSON is a menu an agent waits on, put to the operator
// (ADR-0067). Its text shows the pane and each option with its keys.
type PromptQuestionJSON struct {
	ID    string    `json:"id"`
	Agent string    `json:"agent"`
	Text  string    `json:"text"`
	Asked time.Time `json:"asked"`
}
