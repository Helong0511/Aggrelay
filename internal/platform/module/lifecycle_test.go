package module

import (
	"context"
	"errors"
	"testing"
)

type lifeMod struct {
	Static
	inits, starts, stops *[]string
}

func (m lifeMod) Initialize(context.Context) error {
	*m.inits = append(*m.inits, m.M.Code)
	return nil
}
func (m lifeMod) Start(context.Context) error {
	*m.starts = append(*m.starts, m.M.Code)
	return nil
}
func (m lifeMod) Stop(context.Context) error {
	*m.stops = append(*m.stops, m.M.Code)
	return nil
}

func TestLifecycleOrderAndHooks(t *testing.T) {
	t.Parallel()
	var inits, starts, stops []string
	r := NewRegistry()
	mustRegister(t, r, Meta{Code: "core", Name: "Core", Version: "1.0.0"})
	if err := r.Register(lifeMod{
		Static: Static{M: Meta{Code: "a", Name: "A", Version: "1.0.0", Dependencies: []string{"core"}}},
		inits:  &inits, starts: &starts, stops: &stops,
	}); err != nil {
		t.Fatal(err)
	}
	if err := r.Register(lifeMod{
		Static: Static{M: Meta{Code: "b", Name: "B", Version: "1.0.0", Dependencies: []string{"a"}}},
		inits:  &inits, starts: &starts, stops: &stops,
	}); err != nil {
		t.Fatal(err)
	}
	enabled := []string{"core", "a", "b"}
	if err := r.RunInitialize(context.Background(), enabled); err != nil {
		t.Fatal(err)
	}
	if err := r.RunStart(context.Background(), enabled); err != nil {
		t.Fatal(err)
	}
	if err := r.RunStop(context.Background(), enabled); err != nil {
		t.Fatal(err)
	}
	// core 无 Lifecycle；a 依赖 core，b 依赖 a → start a then b；stop b then a
	if len(inits) != 2 || inits[0] != "a" || inits[1] != "b" {
		t.Fatalf("inits=%v", inits)
	}
	if len(starts) != 2 || starts[0] != "a" || starts[1] != "b" {
		t.Fatalf("starts=%v", starts)
	}
	if len(stops) != 2 || stops[0] != "b" || stops[1] != "a" {
		t.Fatalf("stops=%v", stops)
	}
}

func TestHooksLifecycle(t *testing.T) {
	t.Parallel()
	called := 0
	h := Hooks{
		M: Meta{Code: "hook", Name: "Hook", Version: "1.0.0"},
		OnStart: func(context.Context) error {
			called++
			return nil
		},
		OnStop: func(context.Context) error {
			return errors.New("stop boom")
		},
	}
	r := NewRegistry()
	if err := r.Register(h); err != nil {
		t.Fatal(err)
	}
	if err := r.RunStart(context.Background(), nil); err != nil {
		t.Fatal(err)
	}
	if called != 1 {
		t.Fatalf("called=%d", called)
	}
	if err := r.RunStop(context.Background(), nil); err == nil {
		t.Fatal("expected stop error")
	}
}
