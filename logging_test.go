package bete

import (
	"testing"

	"github.com/yi-jiayu/ted"
)

func TestUpdateAction(t *testing.T) {
	command := func(text string, length int) *ted.Message {
		return &ted.Message{
			Text:     text,
			Entities: []ted.MessageEntity{{Type: "bot_command", Offset: 0, Length: length}},
		}
	}
	tests := []struct {
		name   string
		update ted.Update
		want   string
	}{
		{"known command", ted.Update{Message: command("/favourites", 11)}, "command:favourites"},
		{"privacy command", ted.Update{Message: command("/privacy", 8)}, "command:privacy"},
		{"recap command", ted.Update{Message: command("/recap", 6)}, "command:recap"},
		{"bus stop code command", ted.Update{Message: command("/96049", 6)}, "command:code"},
		{"invalid command", ted.Update{Message: command("/hello", 6)}, "command:invalid"},
		{"text", ted.Update{Message: &ted.Message{Text: "96049 5 24"}}, "text"},
		{"reply", ted.Update{Message: &ted.Message{Text: "96049", ReplyToMessage: &ted.Message{}}}, "reply"},
		{"location", ted.Update{Message: &ted.Message{Location: &ted.Location{}}}, "location"},
		{"non-text", ted.Update{Message: &ted.Message{}}, "non_text"},
		{"refresh", ted.Update{CallbackQuery: &ted.CallbackQuery{Data: CallbackData{Type: callbackRefresh}.Encode()}}, "callback:refresh"},
		{"unknown callback", ted.Update{CallbackQuery: &ted.CallbackQuery{Data: `{"t":"nope"}`}}, "callback:unknown"},
		{"invalid callback", ted.Update{CallbackQuery: &ted.CallbackQuery{Data: "garbage"}}, "callback:invalid"},
		{"inline query", ted.Update{InlineQuery: &ted.InlineQuery{}}, "inline_query"},
		{"chosen inline result", ted.Update{ChosenInlineResult: &ted.ChosenInlineResult{}}, "chosen_inline_result"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := updateAction(tt.update); got != tt.want {
				t.Errorf("updateAction() = %q, want %q", got, tt.want)
			}
		})
	}
}
