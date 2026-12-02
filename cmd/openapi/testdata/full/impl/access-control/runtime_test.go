package accessControl

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/doejon/jonson"
)

// headerAuth authenticates and authorizes every caller sending X-Account
type headerAuth struct{}

func (headerAuth) IsAuthenticated(ctx *jonson.Context) (*string, error) {
	a := jonson.RequireHttpRequest(ctx).Header.Get("X-Account")
	if a == "" {
		return nil, nil
	}
	return &a, nil
}

func (h headerAuth) IsAuthorized(ctx *jonson.Context) (*string, error) { return h.IsAuthenticated(ctx) }

func server() http.Handler {
	factory := jonson.NewFactory()
	factory.RegisterProvider(jonson.NewAuthProvider(headerAuth{}))
	mh := jonson.NewMethodHandler(factory, jonson.NewDebugSecret(), &jonson.MethodHandlerOptions{
		MissingValidationLevel:      jonson.MissingValidationLevelFatal,
		MissingFieldValidationLevel: jonson.MissingValidationLevelFatal,
	})
	mh.RegisterSystem(NewAccessControl())
	rx := jonson.NewHttpRegexpHandler(factory, mh)
	RegisterAccessControlHttp(rx, &AccessControlHttp{})
	return jonson.NewServer(jonson.NewHttpMethodHandler(mh), rx)
}

func call(t *testing.T, method, path, account, body string) (int, string) {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if account != "" {
		req.Header.Set("X-Account", account)
	}
	rec := httptest.NewRecorder()
	server().ServeHTTP(rec, req)
	b, _ := io.ReadAll(rec.Body)
	return rec.Code, string(b)
}

// paths returns all error paths of an error response
func paths(t *testing.T, body string) []string {
	t.Helper()
	var resp struct {
		Error *jonson.Error `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &resp); err != nil || resp.Error == nil {
		var e jonson.Error
		if err := json.Unmarshal([]byte(body), &e); err != nil {
			t.Fatalf("no error in %s", body)
		}
		resp.Error = &e
	}
	var out []string
	if resp.Error.Data != nil {
		for _, d := range resp.Error.Data.Details {
			if d.Data != nil {
				out = append(out, strings.Join(d.Data.Path, "."))
			}
		}
	}
	return out
}

const grant = "/access-control/grant-access.v1"
const acc = "0f8fad5b-d9cb-469f-a165-70867728950e"
const role = "7c9e6679-7425-40de-944b-e07fc1f90ae7"

func TestRpc(t *testing.T) {
	code, body := call(t, "POST", grant, "alice", `{"accountUuid":"`+acc+`","roleUuid":"`+role+`","reason":"onboarding"}`)
	if code != 200 || !strings.Contains(body, `"granted"`) {
		t.Fatalf("valid call: %d %s", code, body)
	}
	// a malformed uuid cannot be decoded into uuid.UUID: a generic invalid params error
	for _, bad := range []string{`"accountUuid":"nope"`, `"accountUuid":"` + acc + `","watcherUuid":["bad"]`} {
		code, body = call(t, "POST", grant, "alice", `{`+bad+`,"roleUuid":"`+role+`","reason":"onboarding"}`)
		if code != 400 || !strings.Contains(body, `"code":-32602`) {
			t.Fatalf("malformed uuid %s: %d %s", bad, code, body)
		}
	}
	code, body = call(t, "POST", grant, "alice", `{"roleUuid":"`+role+`","reason":"x","scope":"world","tags":[],"priority":11,"permission":"root"}`)
	if code != 400 {
		t.Fatalf("invalid call: %d %s", code, body)
	}
	got := strings.Join(paths(t, body), ",")
	for _, want := range []string{"accountUuid", "reason", "scope", "tags", "priority", "permission"} {
		if !strings.Contains(","+got+",", ","+want+",") {
			t.Errorf("missing error path %s in %s", want, got)
		}
	}
	// format time is RFC 3339 full-time: an offset is required, fractional seconds are allowed
	for value, valid := range map[string]bool{"12:30:00Z": true, "12:30:00.5+02:00": true, "12:30:00": false} {
		code, body = call(t, "POST", grant, "alice", `{"accountUuid":"`+acc+`","roleUuid":"`+role+`","reason":"onboarding","dailyFromTime":"`+value+`"}`)
		if valid && code != 200 || !valid && (code != 400 || strings.Join(paths(t, body), ",") != "dailyFromTime") {
			t.Fatalf("dailyFromTime %s: %d %s", value, code, body)
		}
	}
	// the handwritten JonsonValidate (validate.go) adds a rule to the contract's rules
	code, body = call(t, "POST", grant, "alice", `{"accountUuid":"`+acc+`","roleUuid":"`+role+`","reason":"none","priority":11}`)
	if code != 400 || strings.Join(paths(t, body), ",") != "priority,reason" {
		t.Fatalf("custom rule: %d %s", code, body)
	}
	if code, body = call(t, "POST", grant, "", `{"accountUuid":"`+acc+`","roleUuid":"`+role+`","reason":"onboarding"}`); code != 403 {
		t.Fatalf("unauthorized call: %d %s", code, body)
	}
	if code, body = call(t, "POST", "/access-control/revoke-access.v2", "alice", `{"grantUuid":"`+acc+`"}`); code != 500 || !strings.Contains(body, "30001") {
		t.Fatalf("application error: %d %s", code, body)
	}
}

func TestHttp(t *testing.T) {
	export := "/access-control/grants/" + role + "/export"
	code, body := call(t, "GET", export+"?format=csv&limit=3&watcherUuid="+acc+"&watcherUuid="+acc, "alice", "")
	if code != 200 || !strings.Contains(body, role+",alice,csv,3,2") {
		t.Fatalf("export: %d %s", code, body)
	}
	if code, body = call(t, "POST", export+"?format=csv", "alice", ""); code != 405 {
		t.Fatalf("wrong method: %d %s", code, body)
	}
	if code, body = call(t, "GET", export+"?format=csv", "", ""); code != 403 {
		t.Fatalf("unauthorized: %d %s", code, body)
	}
	code, body = call(t, "GET", "/access-control/grants/nope/export?limit=abc", "alice", "")
	if code != 400 || strings.Join(paths(t, body), ",") != "grantUuid,format,limit" {
		t.Fatalf("invalid query: %d %s", code, body)
	}
	code, body = call(t, "GET", export+"?format=pdf&limit=0", "alice", "")
	if code != 400 || strings.Join(paths(t, body), ",") != "format,limit" {
		t.Fatalf("invalid params: %d %s", code, body)
	}
	if code, body = call(t, "POST", "/access-control/webhooks/okta", "", `{"event_type":"user.created"}`); code != 204 {
		t.Fatalf("webhook: %d %s", code, body)
	}
	code, body = call(t, "POST", "/access-control/webhooks/okta", "", `{"event_type":"user.created","unknown":1}`)
	if code != 400 || strings.Join(paths(t, body), ",") != "body" {
		t.Fatalf("unknown field: %d %s", code, body)
	}
	// a body above MaxBytes (5 MB by default) keeps jonson's own error: 413, not invalid params
	if code, body = call(t, "POST", "/access-control/webhooks/okta", "", `{"event_type":"`+strings.Repeat("a", 6e6)+`"}`); code != 413 || !strings.Contains(body, `"code":-32004`) {
		t.Fatalf("too large: %d %.200s", code, body)
	}
	for _, trailing := range []string{`{"event_type":"user.created"} {}`, `{"event_type":"user.created"} x`} {
		code, body = call(t, "POST", "/access-control/webhooks/okta", "", trailing)
		if code != 400 || strings.Join(paths(t, body), ",") != "body" {
			t.Fatalf("trailing data %s: %d %s", trailing, code, body)
		}
	}
	code, body = call(t, "GET", "/access-control/grants/00000000-0000-0000-0000-000000000000/export?format=csv", "alice", "")
	if code != 400 || strings.Join(paths(t, body), ",") != "grantUuid" {
		t.Fatalf("nil uuid: %d %s", code, body)
	}
	code, body = call(t, "POST", "/access-control/webhooks/okta", "", "")
	if code != 400 || strings.Join(paths(t, body), ",") != "body" {
		t.Fatalf("missing body: %d %s", code, body)
	}
	code, body = call(t, "POST", "/access-control/webhooks/okta", "", `{}`)
	if code != 400 || strings.Join(paths(t, body), ",") != "body.event_type" {
		t.Fatalf("invalid body: %d %s", code, body)
	}
	if code, body = call(t, "GET", "/access-control/status", "", ""); code != 200 || body != "UP" {
		t.Fatalf("status: %d %s", code, body)
	}
}

// the generated parse step can be tested without a server: it only needs the request
func TestParseHttpParams(t *testing.T) {
	r := &jonson.HttpRequest{Request: httptest.NewRequest("GET", "/x?format=csv&limit=abc&watcherUuid="+acc, nil)}
	p := &ExportGrantV1HttpParams{}
	errs := p.jonsonOpenapiParse(nil, &jonson.HttpRegexpMatchedParts{Parts: []string{"", role}}, r)
	if len(errs) != 1 || errs[0].Data.Path[0] != "limit" {
		t.Fatalf("errs = %v", errs)
	}
	if p.GrantUuid.String() != role || p.Format != "csv" || len(p.WatcherUuid) != 1 || p.WatcherUuid[0].String() != acc {
		t.Fatalf("p = %+v", p)
	}
}
