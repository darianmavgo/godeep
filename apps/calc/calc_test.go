package calc

import (
	"bytes"
	"context"
	"math"
	"strings"
	"testing"

	"gioui.org/widget/material"

	"godeep/kernel/prog"
)

func TestEvalExpressions(t *testing.T) {
	tests := []struct {
		expr string
		want float64
	}{
		{"2+2*3", 8},
		{"(2+2)*3", 12},
		{"10 - 3 - 2", 5},
		{"20 / 4 / 2", 2.5},
		{"10 % 3", 1},
		{"2^3^2", 512},
		{"-2^2", -4},
		{"(-2)^2", 4},
		{"2^-3", 0.125},
		{"+5 + -3", 2},
		{"1e3 + 2.5e-1", 1000.25},
		{"sqrt(81)", 9},
		{"abs(-42.5)", 42.5},
		{"sin(0)", 0},
		{"cos(0)", 1},
		{"tan(0)", 0},
		{"sin(pi/2)", 1},
		{"cos(pi)", -1},
		{"log(1000)", 3},
		{"ln(e^4)", 4},
		{"SQRT(ABS(-16)) + PI*0", 4},
	}

	for _, tc := range tests {
		got, err := Eval(tc.expr)
		if err != nil {
			t.Errorf("Eval(%q) unexpected error: %v", tc.expr, err)
			continue
		}
		if math.Abs(got-tc.want) > 1e-9 {
			t.Errorf("Eval(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}
}

func TestEvalErrors(t *testing.T) {
	bad := []string{
		"",
		"   ",
		"1 / 0",
		"5 % 0",
		"sqrt(-1)",
		"log(0)",
		"ln(-5)",
		"(1 + 2",
		"1 + 2)",
		"foo(1)",
		"unknownVar + 1",
		"2 + * 3",
		"2 @ 3",
	}
	for _, expr := range bad {
		if v, err := Eval(expr); err == nil {
			t.Errorf("Eval(%q) = %v, want error", expr, v)
		}
	}
}

func TestFormatResult(t *testing.T) {
	if got := FormatResult(-0.0); got != "0" {
		t.Errorf("FormatResult(-0.0) = %q, want 0", got)
	}
	if got := FormatResult(math.Sin(math.Pi)); got != "0" {
		t.Errorf("FormatResult(sin(pi)) = %q, want 0", got)
	}
	if got := FormatResult(42.0); got != "42" {
		t.Errorf("FormatResult(42.0) = %q, want 42", got)
	}
	if got := FormatResult(3.25); got != "3.25" {
		t.Errorf("FormatResult(3.25) = %q, want 3.25", got)
	}
}

func TestRunInteractive(t *testing.T) {
	in := strings.NewReader("2 + 3\nans * 4\n1 / 0\nquit\n999\n")
	var out, errBuf bytes.Buffer
	if err := RunInteractive(context.Background(), in, &out, &errBuf); err != nil {
		t.Fatalf("RunInteractive error: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 2 || lines[0] != "5" || lines[1] != "20" {
		t.Fatalf("stdout = %q, want 5\\n20", out.String())
	}
	if !strings.Contains(errBuf.String(), "division by zero") {
		t.Fatalf("stderr = %q, want division by zero", errBuf.String())
	}
}

func TestRunInteractiveCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := RunInteractive(ctx, strings.NewReader("1+1\n"), &bytes.Buffer{}, &bytes.Buffer{})
	if err != context.Canceled {
		t.Fatalf("got err=%v, want context.Canceled", err)
	}
}

func TestProgRegistered(t *testing.T) {
	if _, ok := prog.Lookup("calc"); !ok {
		t.Fatal("calc program not registered via prog.Register")
	}
}

func TestGioAppKeypadAndHistory(t *testing.T) {
	app := NewGioApp(material.NewTheme(), GioOptions{})
	app.PressKey("2")
	app.PressKey("+")
	app.PressKey("3")
	app.PressKey("*")
	app.PressKey("4")
	if got := app.Result(); got != "14" {
		t.Fatalf("live preview = %q, want 14", got)
	}
	app.PressKey("=")
	if got := app.Result(); got != "14" {
		t.Fatalf("evaluated result = %q, want 14", got)
	}
	if got := app.Expr(); got != "14" {
		t.Fatalf("expr after evaluate = %q, want 14", got)
	}
	hist := app.History()
	if len(hist) != 1 || hist[0].Expr != "2+3*4" || hist[0].Result != "14" {
		t.Fatalf("unexpected history: %+v", hist)
	}

	// Error handling on invalid expression.
	app.SetExpr("1/0")
	if app.Evaluate() {
		t.Fatal("expected Evaluate() to fail on 1/0")
	}
	if !strings.Contains(app.ErrText(), "division by zero") {
		t.Fatalf("ErrText = %q, want division by zero", app.ErrText())
	}

	// Backspace and Clear.
	app.SetExpr("123")
	app.Backspace()
	if got := app.Expr(); got != "12" {
		t.Fatalf("after Backspace, Expr = %q, want 12", got)
	}
	app.Clear()
	if got := app.Expr(); got != "" || app.Result() != "0" {
		t.Fatalf("after Clear, Expr=%q Result=%q", app.Expr(), app.Result())
	}
}
