package ship_test

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/jmmaranan/ship"
)

type jsonSchema struct {
	Type                 json.RawMessage            `json:"type"`
	Format               string                     `json:"format"`
	Ref                  string                     `json:"$ref"`
	AnyOf                []jsonSchema               `json:"anyOf"`
	Items                *jsonSchema                `json:"items"`
	MinItems             int                        `json:"minItems"`
	MaxItems             int                        `json:"maxItems"`
	AdditionalProperties *jsonSchema                `json:"additionalProperties"`
	Properties           map[string]json.RawMessage `json:"properties"`
	Required             []string                   `json:"required"`
}

type schemaField struct {
	Schema   *jsonSchema
	Required bool
}

type openRPCDoc struct {
	Components struct {
		Schemas map[string]jsonSchema `json:"schemas"`
	} `json:"components"`
	Methods []struct {
		Name   string `json:"name"`
		Params []struct {
			Name     string     `json:"name"`
			Required bool       `json:"required"`
			Schema   jsonSchema `json:"schema"`
		} `json:"params"`
		Errors []struct {
			Message string `json:"message"`
			Data    struct {
				Kind string `json:"kind"`
			} `json:"data"`
		} `json:"errors"`
	} `json:"methods"`
}

func loadSchema(t *testing.T) openRPCDoc {
	t.Helper()
	raw, err := os.ReadFile("hc-schema.json")
	if err != nil {
		t.Fatalf("read hc-schema.json: %v", err)
	}
	var doc openRPCDoc
	if err = json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("parse hc-schema.json: %v", err)
	}
	return doc
}

func schemaProps(t *testing.T, doc openRPCDoc, names ...string) map[string]schemaField {
	t.Helper()
	props := make(map[string]schemaField)
	for _, name := range names {
		s, ok := doc.Components.Schemas[name]
		if !ok {
			t.Fatalf("schema %q not found in hc-schema.json", name)
		}
		req := make(map[string]bool, len(s.Required))
		for _, r := range s.Required {
			req[r] = true
		}
		for k, raw := range s.Properties {
			var prop jsonSchema
			if err := json.Unmarshal(raw, &prop); err != nil {
				t.Fatalf("schema %s.%s: %v", name, k, err)
			}
			props[k] = schemaField{Schema: &prop, Required: req[k]}
		}
	}
	return props
}

func methodParams(t *testing.T, doc openRPCDoc, methodName string) map[string]schemaField {
	t.Helper()
	for _, m := range doc.Methods {
		if m.Name == methodName {
			params := make(map[string]schemaField, len(m.Params))
			for i := range m.Params {
				p := &m.Params[i]
				params[p.Name] = schemaField{Schema: &p.Schema, Required: p.Required}
			}
			return params
		}
	}
	t.Fatalf("method %q not found in hc-schema.json", methodName)
	return nil
}

func parseSchemaTypes(raw json.RawMessage) (nonNull string, nullable bool) {
	if len(raw) == 0 {
		return "", false
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		if single == "null" {
			return "", true
		}
		return single, false
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		for _, item := range list {
			if item == "null" {
				nullable = true
			} else {
				nonNull = item
			}
		}
	}
	return nonNull, nullable
}

func unwrapSchema(s *jsonSchema) (eff *jsonSchema, nullable bool) {
	if s == nil {
		return nil, false
	}
	if len(s.AnyOf) == 2 {
		for i := range s.AnyOf {
			tName, isNull := parseSchemaTypes(s.AnyOf[i].Type)
			if tName == "" && isNull {
				other, _ := unwrapSchema(&s.AnyOf[1-i])
				return other, true
			}
		}
	}
	_, isNull := parseSchemaTypes(s.Type)
	return s, isNull
}

func checkIntegerKind(t *testing.T, label string, k reflect.Kind, format string) {
	t.Helper()
	want := map[string]reflect.Kind{
		"uint8":  reflect.Uint8,
		"uint16": reflect.Uint16,
		"uint32": reflect.Uint32,
		"uint64": reflect.Uint64,
		"int32":  reflect.Int32,
	}
	if format == "uint" {
		if k != reflect.Uint && k != reflect.Uint32 && k != reflect.Uint64 {
			t.Errorf("%s: integer kind %v does not match schema format uint", label, k)
		}
		return
	}
	if wk, ok := want[format]; ok && k != wk {
		t.Errorf("%s: integer kind %v, want %v (format %s)", label, k, wk, format)
	}
}

func checkRefType(t *testing.T, label, ref string, base reflect.Type) {
	t.Helper()
	parts := strings.Split(ref, "/")
	refName := parts[len(parts)-1]
	if refName == "IdleOrWorking" {
		if base.Kind() != reflect.String {
			t.Errorf("%s: ref %s expects string, got %v", label, refName, base)
		}
		return
	}
	if base.Kind() != reflect.Struct || !strings.HasPrefix(refName, base.Name()) {
		t.Errorf("%s: ref %s does not match Go type %v", label, refName, base)
	}
}

func checkSchemaType(t *testing.T, label string, goType reflect.Type, raw *jsonSchema, isRequest bool) {
	t.Helper()
	eff, nullable := unwrapSchema(raw)
	if eff == nil {
		return
	}
	if nullable && !isRequest && goType.Kind() != reflect.Pointer && goType.Kind() != reflect.Slice && goType.Kind() != reflect.Map {
		t.Errorf("%s: nullable schema requires pointer/slice/map, got %v", label, goType)
	}
	base := goType
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	if eff.Ref != "" {
		checkRefType(t, label, eff.Ref, base)
		return
	}
	checkPrimitiveSchema(t, label, base, eff, isRequest)
}

func checkPrimitiveSchema(t *testing.T, label string, base reflect.Type, eff *jsonSchema, isRequest bool) {
	t.Helper()
	tName, _ := parseSchemaTypes(eff.Type)
	switch tName {
	case "string":
		if base.Kind() != reflect.String {
			t.Errorf("%s: got %v, want string", label, base)
		}
	case "boolean":
		if base.Kind() != reflect.Bool {
			t.Errorf("%s: got %v, want bool", label, base)
		}
	case "number":
		if base.Kind() != reflect.Float64 {
			t.Errorf("%s: got %v, want float64", label, base)
		}
	case "integer":
		checkIntegerKind(t, label, base.Kind(), eff.Format)
	case "array":
		checkArrayType(t, label, base, eff)
	case "object":
		checkObjectType(t, label, base, eff, isRequest)
	}
}

func checkObjectType(t *testing.T, label string, base reflect.Type, eff *jsonSchema, isRequest bool) {
	t.Helper()
	if eff.AdditionalProperties == nil {
		return
	}
	if base.Kind() != reflect.Map || base.Key().Kind() != reflect.String {
		t.Errorf("%s: got %v, want map[string]...", label, base)
		return
	}
	checkSchemaType(t, label+".<val>", base.Elem(), eff.AdditionalProperties, isRequest)
}

func checkArrayType(t *testing.T, label string, base reflect.Type, eff *jsonSchema) {
	t.Helper()
	if eff.MinItems > 0 && eff.MinItems == eff.MaxItems {
		if base.Kind() != reflect.Array || base.Len() != eff.MinItems {
			t.Errorf("%s: got %v, want [%d]...", label, base, eff.MinItems)
			return
		}
	} else if base.Kind() != reflect.Slice {
		t.Errorf("%s: got %v, want slice", label, base)
		return
	}
	if eff.Items != nil {
		checkSchemaType(t, label+"[]", base.Elem(), eff.Items, false)
	}
}

func assertTwoWayJSONTags(t *testing.T, typ reflect.Type, fields map[string]schemaField, allowedOmissions map[string]bool, isRequest bool) {
	t.Helper()
	goTags := make(map[string]bool, typ.NumField())
	for i := range typ.NumField() {
		f := typ.Field(i)
		tag := f.Tag.Get("json")
		if tag == "" || tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		goTags[name] = true
		sf, ok := fields[name]
		if !ok {
			t.Errorf("%s.%s has json tag %q not present in hc-schema.json", typ.Name(), f.Name, name)
			continue
		}
		checkSchemaType(t, typ.Name()+"."+f.Name, f.Type, sf.Schema, isRequest)
	}
	for k := range fields {
		if !goTags[k] && !allowedOmissions[k] {
			t.Errorf("hc-schema.json property %q missing from %s (and not in allowedOmissions)", k, typ.Name())
		}
	}
}

func declaredErrorKinds() map[ship.ErrorKind]bool {
	return map[ship.ErrorKind]bool{
		ship.ErrAlreadyAdded:          true,
		ship.ErrBlocked:               true,
		ship.ErrCancelled:             true,
		ship.ErrConfig:                true,
		ship.ErrConflict:              true,
		ship.ErrDenied:                true,
		ship.ErrEditFailed:            true,
		ship.ErrFinished:              true,
		ship.ErrHCMissing:             true,
		ship.ErrIncompatible:          true,
		ship.ErrInternal:              true,
		ship.ErrInvalid:               true,
		ship.ErrInvalidTemplate:       true,
		ship.ErrIO:                    true,
		ship.ErrLive:                  true,
		ship.ErrMachineUnknown:        true,
		ship.ErrNameTaken:             true,
		ship.ErrNeedsFramed:           true,
		ship.ErrNeedsTarget:           true,
		ship.ErrNeedsUpdate:           true,
		ship.ErrNotFound:              true,
		ship.ErrNotText:               true,
		ship.ErrSpawnFailed:           true,
		ship.ErrStatusMismatch:        true,
		ship.ErrUnavailable:           true,
		ship.ErrUnreachable:           true,
		ship.ErrUnsupportedGeneration: true,
	}
}

func TestSchemaDriftAudit(t *testing.T) {
	t.Parallel()

	doc := loadSchema(t)

	schemaChecks := []struct {
		typ     reflect.Type
		schemas []string
	}{
		{reflect.TypeFor[ship.CoreInfo](), []string{"CoreInfo"}},
		{reflect.TypeFor[ship.Display](), []string{"Display"}},
		{reflect.TypeFor[ship.InitialSize](), []string{"InitialSize"}},
		{reflect.TypeFor[ship.Status](), []string{"Status"}},
		{reflect.TypeFor[ship.Foreground](), []string{"Foreground"}},
		{reflect.TypeFor[ship.FirstMessage](), []string{"FirstMessage"}},
		{reflect.TypeFor[ship.Terminal](), []string{"Terminal"}},
		{reflect.TypeFor[ship.Machine](), []string{"Machine", "MachineView"}},
		{reflect.TypeFor[ship.Template](), []string{"TemplateInfo"}},
		{reflect.TypeFor[ship.ReadResult](), []string{"ReadResult"}},
		{reflect.TypeFor[ship.SendResult](), []string{"SendResult"}},
		{reflect.TypeFor[ship.WaitResult](), []string{"WaitResult"}},
	}
	for _, tc := range schemaChecks {
		t.Run("schema/"+tc.typ.Name(), func(t *testing.T) {
			t.Parallel()
			assertTwoWayJSONTags(t, tc.typ, schemaProps(t, doc, tc.schemas...), nil, false)
		})
	}

	methodChecks := []struct {
		typ       reflect.Type
		method    string
		omissions map[string]bool
	}{
		{
			typ:       reflect.TypeFor[ship.RunRequest](),
			method:    "terminal.run",
			omissions: map[string]bool{"die_with_parent": true, "timeout": true, "wait": true},
		},
		{typ: reflect.TypeFor[ship.AttachRequest](), method: "terminal.attach"},
		{typ: reflect.TypeFor[ship.SendRequest](), method: "terminal.send"},
		{typ: reflect.TypeFor[ship.MachineAddRequest](), method: "machine.add"},
	}
	for _, tc := range methodChecks {
		t.Run("method/"+tc.method, func(t *testing.T) {
			t.Parallel()
			assertTwoWayJSONTags(t, tc.typ, methodParams(t, doc, tc.method), tc.omissions, true)
		})
	}

	t.Run("error_kinds", func(t *testing.T) {
		t.Parallel()
		known := declaredErrorKinds()
		for _, m := range doc.Methods {
			for _, e := range m.Errors {
				if !known[ship.ErrorKind(e.Message)] {
					t.Errorf("method %s error message %q has no matching ship.ErrorKind constant", m.Name, e.Message)
				}
				if e.Data.Kind != "" && !known[ship.ErrorKind(e.Data.Kind)] {
					t.Errorf("method %s error data.kind %q has no matching ship.ErrorKind constant", m.Name, e.Data.Kind)
				}
			}
		}
	})
}

func strictRoundTrip[T any](t *testing.T, raw string) T {
	t.Helper()
	var first T
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&first); err != nil {
		t.Fatalf("strict decode failed: %v", err)
	}
	encoded, err := json.Marshal(first)
	if err != nil {
		t.Fatalf("marshal failed: %v", err)
	}
	var second T
	dec2 := json.NewDecoder(bytes.NewReader(encoded))
	dec2.DisallowUnknownFields()
	if err := dec2.Decode(&second); err != nil {
		t.Fatalf("re-decode failed: %v", err)
	}
	if !reflect.DeepEqual(first, second) {
		t.Fatalf("round-trip mismatch:\nfirst:  %+v\nsecond: %+v", first, second)
	}
	return first
}

func TestStrictJSONRoundTrip(t *testing.T) {
	t.Parallel()

	localTerm := `{
		"address": "t9s",
		"name": "ship-v2-dev",
		"labels": {"herdr.space": "sp-1", "herdr.tab": "tb-1", "where": "ship / 2", "herdr.seen": "3"},
		"argv": ["/bin/zsh"],
		"cwd": "/home/user/workspace/ship",
		"state": "live",
		"created_ms": 1700000000000,
		"screen": "exact",
		"cols": 120,
		"rows": 40,
		"pid": 4242,
		"keep": true,
		"turn": 4,
		"reported": true,
		"status": {"state": "blocked", "kind": "permission", "progress": 50, "app": "claude", "title": "Approve", "msg": "Run tests?"},
		"records": {"claude": {"state": "blocked", "kind": "permission"}},
		"foreground": {"pid": 4300, "name": "claude", "argv": ["claude", "--resume"], "cwd": "/home/user/workspace/ship"},
		"first_message": {"sent": true, "started": true, "turn": 1}
	}`
	gotLocal := strictRoundTrip[ship.Terminal](t, localTerm)
	if gotLocal.Machine() != "" || gotLocal.LocalAddress() != "t9s" {
		t.Fatalf("unexpected local address split: machine=%q local=%q", gotLocal.Machine(), gotLocal.LocalAddress())
	}

	remoteTerm := `{
		"address": "rohan/t7",
		"labels": {"herdr.pinned": "1"},
		"argv": ["bash"],
		"cwd": "/srv/app",
		"state": "finished",
		"created_ms": 1700000000001,
		"finished_ms": 1700000005000,
		"screen": "inexact",
		"cols": 80,
		"rows": 24,
		"exit_code": 0
	}`
	gotRemote := strictRoundTrip[ship.Terminal](t, remoteTerm)
	if gotRemote.Machine() != "rohan" || gotRemote.LocalAddress() != "t7" {
		t.Fatalf("unexpected remote address split: machine=%q local=%q", gotRemote.Machine(), gotRemote.LocalAddress())
	}

	machineJSON := `{
		"name": "rohan",
		"target": "ssh://rohan",
		"id": "m-123",
		"host": "rohan.local",
		"version": "0.1.23",
		"state": "connected",
		"keeps_running_after_logout": true,
		"logout_linger_user": "jmmaranan"
	}`
	strictRoundTrip[ship.Machine](t, machineJSON)

	templateJSON := `{
		"name": "codex",
		"description": "OpenAI Codex agent",
		"command": "codex"
	}`
	strictRoundTrip[ship.Template](t, templateJSON)

	sendResultJSON := `{
		"turn": 2,
		"started": true,
		"status": "done",
		"wait": {
			"terminal": "t9s",
			"ended": true,
			"reason": "status",
			"turn": 2,
			"status": "done",
			"children": []
		}
	}`
	strictRoundTrip[ship.SendResult](t, sendResultJSON)

	waitBytes, err := json.Marshal(ship.WaitResult{Terminal: "t1", Ended: true, Reason: "exit", Turn: 1})
	if err != nil {
		t.Fatalf("marshal WaitResult value: %v", err)
	}
	if !strings.Contains(string(waitBytes), `"children":[]`) {
		t.Fatalf("WaitResult value must serialize nil Children as [], got %s", waitBytes)
	}
}

func TestAddressHelpers(t *testing.T) {
	t.Parallel()

	splitTests := []struct {
		addr, wantMachine, wantLocal string
	}{
		{"t7", "", "t7"},
		{"rohan/t7", "rohan", "t7"},
		{"/t7", "", "/t7"},
		{"rohan/", "", "rohan/"},
		{"", "", ""},
		{"a/b/c", "a", "b/c"},
	}
	for _, tc := range splitTests {
		m, id := ship.SplitAddr(tc.addr)
		if m != tc.wantMachine || id != tc.wantLocal {
			t.Errorf("SplitAddr(%q) = (%q, %q), want (%q, %q)", tc.addr, m, id, tc.wantMachine, tc.wantLocal)
		}
	}

	if got := ship.QualifyAddr("t7", "rohan"); got != "rohan/t7" {
		t.Errorf("QualifyAddr(t7, rohan) = %q", got)
	}
	if got := ship.QualifyAddr("rohan/t7", "rohan"); got != "rohan/t7" {
		t.Errorf("QualifyAddr should be idempotent, got %q", got)
	}
	if got := ship.QualifyAddr("t7", ""); got != "t7" {
		t.Errorf("QualifyAddr(t7, empty) = %q", got)
	}
	if got := ship.QualifyAddr("", "rohan"); got != "" {
		t.Errorf("QualifyAddr(empty, rohan) = %q", got)
	}
	if got := ship.LocalID("rohan/t7", "rohan"); got != "t7" {
		t.Errorf("LocalID(rohan/t7, rohan) = %q", got)
	}
	if got := ship.LocalID("t7", "rohan"); got != "t7" {
		t.Errorf("LocalID(t7, rohan) = %q", got)
	}
	if got := ship.LocalID("rohan/t7", ""); got != "rohan/t7" {
		t.Errorf("LocalID(rohan/t7, empty) = %q", got)
	}
}

func TestTerminalMethods(t *testing.T) {
	t.Parallel()

	var nilTerm *ship.Terminal
	if nilTerm.IsLive() || nilTerm.IsLost() || nilTerm.IsPinned() || nilTerm.HasUnseenDone() || nilTerm.ShouldAdvanceSeen(1) {
		t.Fatal("nil terminal boolean helpers must return false")
	}
	if nilTerm.TriageState() != "idle" || nilTerm.DisplayName() != "" || nilTerm.EffectiveCwd() != "" {
		t.Fatal("nil terminal string helpers returned unexpected values")
	}

	spawnPending := "spawn_pending"
	holderLost := "holder_lost"
	signaled := "signaled"
	pid := uint32(101)
	if (&ship.Terminal{State: "live", Reason: &spawnPending}).IsLost() {
		t.Fatal("spawn_pending terminal must not be reported lost")
	}
	if !(&ship.Terminal{State: "live", Reason: &holderLost}).IsLost() {
		t.Fatal("live terminal with nil PID and holder_lost reason must be lost")
	}
	if !(&ship.Terminal{State: "live", Reason: &signaled}).IsLost() {
		t.Fatal("live terminal with nil PID and signaled reason must be lost")
	}
	if (&ship.Terminal{State: "live", PID: &pid, Reason: &holderLost}).IsLost() {
		t.Fatal("live terminal with PID must not be lost")
	}

	cwdTerm := ship.Terminal{Cwd: "/base", Foreground: &ship.Foreground{Cwd: "/sub"}}
	if got := cwdTerm.EffectiveCwd(); got != "/sub" {
		t.Fatalf("EffectiveCwd() = %q, want /sub", got)
	}
	cwdTerm.Foreground.Cwd = ""
	if got := cwdTerm.EffectiveCwd(); got != "/base" {
		t.Fatalf("EffectiveCwd() fallback = %q, want /base", got)
	}
}

func TestTerminalDisplayNameAndSeen(t *testing.T) {
	t.Parallel()

	name := "  Named  "
	tmpl := "  claude  "
	blank := "   "
	tests := []struct {
		name string
		term ship.Terminal
		want string
	}{
		{name: "prefers Name", term: ship.Terminal{Name: &name, Template: &tmpl, Address: "t1"}, want: "Named"},
		{name: "falls back to Template", term: ship.Terminal{Name: &blank, Template: &tmpl, Address: "t1"}, want: "claude"},
		{name: "falls back to Foreground.Name", term: ship.Terminal{Foreground: &ship.Foreground{Name: "nvim"}, Address: "t1"}, want: "nvim"},
		{name: "falls back to Argv[0] base", term: ship.Terminal{Argv: []string{"/usr/bin/zsh"}, Address: "t1"}, want: "zsh"},
		{name: "whitespace Argv[0] skipped", term: ship.Terminal{Argv: []string{"   "}, Address: "t1"}, want: "t1"},
		{name: "empty Argv[0] skipped", term: ship.Terminal{Argv: []string{""}, Address: "t1"}, want: "t1"},
		{name: "root slash Argv[0] skipped", term: ship.Terminal{Argv: []string{"/"}, Address: "t1"}, want: "t1"},
		{name: "dot Argv[0] skipped", term: ship.Terminal{Argv: []string{"."}, Address: "t1"}, want: "t1"},
		{name: "falls back to Address", term: ship.Terminal{Address: "rohan/t7"}, want: "rohan/t7"},
	}
	for _, tc := range tests {
		if got := tc.term.DisplayName(); got != tc.want {
			t.Errorf("%s: DisplayName() = %q, want %q", tc.name, got, tc.want)
		}
	}

	if _, ok := (&ship.Terminal{Labels: map[string]string{}}).SeenTurn(); ok {
		t.Fatal("missing herdr.seen must return ok=false")
	}
	if _, ok := (&ship.Terminal{Labels: map[string]string{ship.LabelSeen: "abc"}}).SeenTurn(); ok {
		t.Fatal("invalid herdr.seen must return ok=false")
	}
	if seen, ok := (&ship.Terminal{Labels: map[string]string{ship.LabelSeen: "0"}}).SeenTurn(); !ok || seen != 0 {
		t.Fatalf("explicit 0 herdr.seen = (%d, %v), want (0, true)", seen, ok)
	}
	if !(&ship.Terminal{}).ShouldAdvanceSeen(0) {
		t.Fatal("ShouldAdvanceSeen(0) must be true when herdr.seen is absent")
	}
	if !(&ship.Terminal{Labels: map[string]string{ship.LabelSeen: "bad"}}).ShouldAdvanceSeen(1) {
		t.Fatal("ShouldAdvanceSeen(1) must be true when herdr.seen is invalid")
	}
	seenThree := &ship.Terminal{Labels: map[string]string{ship.LabelSeen: "3"}}
	if seenThree.ShouldAdvanceSeen(3) || seenThree.ShouldAdvanceSeen(2) {
		t.Fatal("ShouldAdvanceSeen must not move backwards or rewrite same value")
	}
	if !seenThree.ShouldAdvanceSeen(4) {
		t.Fatal("ShouldAdvanceSeen must return true when turn > seen")
	}
}

func TestTerminalTriage(t *testing.T) {
	t.Parallel()

	triageTests := []struct {
		name     string
		term     ship.Terminal
		wantDone bool
		want     string
	}{
		{
			name:     "blocked never masked by seen",
			term:     ship.Terminal{Turn: 2, Labels: map[string]string{ship.LabelSeen: "5"}, Status: &ship.Status{State: "blocked"}},
			wantDone: false,
			want:     "blocked",
		},
		{
			name:     "error never masked by seen",
			term:     ship.Terminal{Turn: 2, Labels: map[string]string{ship.LabelSeen: "5"}, Status: &ship.Status{State: "error"}},
			wantDone: false,
			want:     "error",
		},
		{
			name:     "working beats unseen turn",
			term:     ship.Terminal{Turn: 3, Labels: map[string]string{ship.LabelSeen: "1"}, Status: &ship.Status{State: "working"}},
			wantDone: true,
			want:     "working",
		},
		{
			name:     "turn 0 done without seen is unseen done",
			term:     ship.Terminal{Turn: 0, Status: &ship.Status{State: "done"}},
			wantDone: true,
			want:     "done",
		},
		{
			name:     "turn 0 done with seen 0 is idle",
			term:     ship.Terminal{Turn: 0, Labels: map[string]string{ship.LabelSeen: "0"}, Status: &ship.Status{State: "done"}},
			wantDone: false,
			want:     "idle",
		},
		{
			name:     "turn 0 unreported shell is idle",
			term:     ship.Terminal{Turn: 0},
			wantDone: false,
			want:     "idle",
		},
		{
			name:     "unseen done with no seen label",
			term:     ship.Terminal{Turn: 1, Status: &ship.Status{State: "done"}},
			wantDone: true,
			want:     "done",
		},
		{
			name:     "turn greater than seen is done",
			term:     ship.Terminal{Turn: 4, Labels: map[string]string{ship.LabelSeen: "2"}, Status: &ship.Status{State: "idle"}},
			wantDone: true,
			want:     "done",
		},
		{
			name:     "seen catches up to turn becomes idle",
			term:     ship.Terminal{Turn: 4, Labels: map[string]string{ship.LabelSeen: "4"}, Status: &ship.Status{State: "done"}},
			wantDone: false,
			want:     "idle",
		},
		{
			name:     "unreported shell without seen is idle",
			term:     ship.Terminal{Turn: 1},
			wantDone: false,
			want:     "idle",
		},
	}
	for _, tc := range triageTests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := tc.term.HasUnseenDone(); got != tc.wantDone {
				t.Errorf("HasUnseenDone() = %v, want %v", got, tc.wantDone)
			}
			if got := tc.term.TriageState(); got != tc.want {
				t.Errorf("TriageState() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTerminalCloneIsolation(t *testing.T) {
	t.Parallel()

	name := "orig"
	kind := "permission"
	progress := uint8(40)
	pid := uint32(99)
	reason := "ok"
	started := true
	turn := uint64(2)

	orig := ship.Terminal{
		Address:      "t1",
		Name:         &name,
		Labels:       map[string]string{ship.LabelPinned: "1"},
		Argv:         []string{"zsh"},
		PID:          &pid,
		Status:       &ship.Status{State: "blocked", Kind: &kind, Progress: &progress},
		Records:      map[string]*ship.Status{"app": {State: "working"}},
		Foreground:   &ship.Foreground{PID: 100, Name: "vim", Argv: []string{"vim", "a.go"}, Cwd: "/x"},
		FirstMessage: &ship.FirstMessage{Sent: true, Reason: &reason, Started: &started, Turn: &turn},
	}
	cp := orig.Clone()

	*cp.Name = "mut"
	cp.Labels[ship.LabelPinned] = ""
	cp.Argv[0] = "bash"
	*cp.PID = 200
	*cp.Status.Kind = "auth"
	*cp.Status.Progress = 90
	cp.Records["app"].State = "error"
	cp.Foreground.Argv[1] = "b.go"
	*cp.FirstMessage.Reason = "changed"
	*cp.FirstMessage.Started = false
	*cp.FirstMessage.Turn = 9

	if *orig.Name != "orig" || !orig.IsPinned() || orig.Argv[0] != "zsh" || *orig.PID != 99 {
		t.Fatal("scalar/slice/map fields mutated on original after Clone")
	}
	if *orig.Status.Kind != "permission" || *orig.Status.Progress != 40 || orig.Records["app"].State != "working" {
		t.Fatal("Status or Records mutated on original after Clone")
	}
	if orig.Foreground.Argv[1] != "a.go" || *orig.FirstMessage.Reason != "ok" || !*orig.FirstMessage.Started || *orig.FirstMessage.Turn != 2 {
		t.Fatal("Foreground or FirstMessage mutated on original after Clone")
	}
}

func TestTerminalDisplayNamePrefersLabelTitle(t *testing.T) {
	name := "proc-name"
	tmpl := "claude"
	term := ship.Terminal{
		Address:  "t1",
		Name:     &name,
		Template: &tmpl,
		Labels:   map[string]string{ship.LabelTitle: "  My Custom Pane  "},
		Argv:     []string{"/bin/bash"},
	}
	if got := term.DisplayName(); got != "My Custom Pane" {
		t.Fatalf("DisplayName() = %q, want %q", got, "My Custom Pane")
	}
	term.Labels[ship.LabelTitle] = "   "
	if got := term.DisplayName(); got != "proc-name" {
		t.Fatalf("DisplayName() with blank LabelTitle = %q, want %q", got, "proc-name")
	}
	delete(term.Labels, ship.LabelTitle)
	term.Name = nil
	if got := term.DisplayName(); got != "claude" {
		t.Fatalf("DisplayName() fallback = %q, want %q", got, "claude")
	}
}
