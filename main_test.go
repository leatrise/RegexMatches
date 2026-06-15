package main

import "testing"

func TestEvaluateRulesReportsMatchesAndFields(t *testing.T) {
	results := EvaluateRules("user=alice id=42\nuser=bob id=77", []Rule{
		{Name: "user", Pattern: `user=(?P<user>\w+) id=(?P<id>\d+)`, Flags: "m"},
		{Name: "missing", Pattern: `email=(?P<email>\S+)`},
	})

	if len(results) != 2 {
		t.Fatalf("got %d results", len(results))
	}
	if !results[0].Matched || results[0].MatchCount != 2 {
		t.Fatalf("expected two matches, got matched=%v count=%d", results[0].Matched, results[0].MatchCount)
	}
	first := results[0].Matches[0]
	if first.Groups[0].Name != "user" || first.Groups[0].Value != "alice" {
		t.Fatalf("unexpected first user field: %+v", first.Groups[0])
	}
	if first.Groups[1].Name != "id" || first.Groups[1].Value != "42" {
		t.Fatalf("unexpected first id field: %+v", first.Groups[1])
	}
	if results[1].Matched {
		t.Fatal("expected second rule to miss")
	}
}

func TestEvaluateRulesReportsCompileErrors(t *testing.T) {
	results := EvaluateRules("abc", []Rule{{Name: "bad", Pattern: `(`}})
	if len(results) != 1 {
		t.Fatalf("got %d results", len(results))
	}
	if results[0].Error == "" {
		t.Fatal("expected compile error")
	}
}

func TestSaveAndLoadWorkspace(t *testing.T) {
	previousFile := workspaceFile
	workspaceFile = t.TempDir() + "/workspace.json"
	t.Cleanup(func() { workspaceFile = previousFile })

	want := WorkspaceState{
		Input: "user=alice id=42",
		Rules: []Rule{{Name: "user", Pattern: `user=(?<user>\w+)`, Flags: "i"}},
	}
	if err := SaveWorkspace(want); err != nil {
		t.Fatalf("save workspace: %v", err)
	}

	got, err := LoadWorkspace()
	if err != nil {
		t.Fatalf("load workspace: %v", err)
	}
	if got.Input != want.Input {
		t.Fatalf("input mismatch: got %q want %q", got.Input, want.Input)
	}
	if len(got.Rules) != 1 || got.Rules[0] != want.Rules[0] {
		t.Fatalf("rules mismatch: got %+v want %+v", got.Rules, want.Rules)
	}
}

func TestEvaluateRulesSupportsNegativeLookahead(t *testing.T) {
	pattern := `^(?!.*交易详情)(.*), -(.*), 当前状态, 支付成功, 支付时间, (.*), 商品, (.*), 商户全称, .*, 支付方式, (.*), 交易单号, .*, 本服务由财付通提供`
	input := `微信支付, -12.50, 当前状态, 支付成功, 支付时间, 2026-05-30 09:30, 商品, 测试商品, 商户全称, 测试商户, 支付方式, 零钱, 交易单号, 123456, 本服务由财付通提供`

	results := EvaluateRules(input, []Rule{{Name: "wechat", Pattern: pattern}})
	if results[0].Error != "" {
		t.Fatalf("unexpected compile error: %s", results[0].Error)
	}
	if !results[0].Matched {
		t.Fatal("expected negative lookahead pattern to match")
	}
	if results[0].Matches[0].Groups[3].Value != "测试商品" {
		t.Fatalf("unexpected product capture: %+v", results[0].Matches[0].Groups[3])
	}

	blocked := "交易详情, " + input
	results = EvaluateRules(blocked, []Rule{{Name: "wechat", Pattern: pattern}})
	if results[0].Matched {
		t.Fatal("expected line containing 交易详情 to be rejected by negative lookahead")
	}
}

func TestInlineFlags(t *testing.T) {
	results := EvaluateRules("ABC", []Rule{{Name: "case", Pattern: `abc`, Flags: "ig"}})
	if !results[0].Matched {
		t.Fatal("expected i flag to match case-insensitively")
	}

	results = EvaluateRules("ABC", []Rule{{Name: "bad", Pattern: `abc`, Flags: "x"}})
	if results[0].Error == "" {
		t.Fatal("expected unsupported flag error")
	}
}
