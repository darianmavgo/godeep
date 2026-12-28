package kernel

import (
	"context"
	"io"

	"github.com/darianmavgo/hostui/uidsl"
	"github.com/darianmavgo/hostui/uiview"
)

type rawExecuter struct{}

func (rawExecuter) Execute(w io.Writer, data any) error {
	if s, ok := data.(string); ok {
		_, err := io.WriteString(w, s)
		return err
	}
	return nil
}

func (s *hostIPCService) liveView() *uiview.View {
	return &uiview.View{
		Name: "live",
		Templates: map[string]uiview.Executer{
			"swiftui": rawExecuter{},
		},
		Data: func(ctx context.Context) (any, error) {
			return uidsl.Get(), nil
		},
		Input: func(ctx context.Context, id, event, value string) (string, error) {
			if id == "_set" && event == "markup" {
				uidsl.Set(uidsl.Expand(value))
				return "updated", nil
			}
			return uidsl.RecordEvent(id, event, value), nil
		},
	}
}
