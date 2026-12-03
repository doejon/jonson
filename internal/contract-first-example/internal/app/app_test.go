package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// admin is the uuid of the seeded admin account, as sent in the X-Account header
var admin = store.AdminUuid.String()

type client struct {
	t   *testing.T
	srv *httptest.Server
}

func (c *client) do(method, path, account, body string) (int, string) {
	c.t.Helper()
	req, _ := http.NewRequest(method, c.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if account != "" {
		req.Header.Set("X-Account", account)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

// call calls a method and decodes the result into out
func (c *client) call(path, body string, out any) {
	c.t.Helper()
	code, resp := c.do("POST", path, admin, body)
	if code != 200 {
		c.t.Fatalf("%s: %d %s", path, code, resp)
	}
	if err := json.Unmarshal([]byte(resp), out); err != nil {
		c.t.Fatal(err)
	}
}

func errCode(t *testing.T, body string) int {
	t.Helper()
	var e jonson.Error
	if err := json.Unmarshal([]byte(body), &e); err != nil {
		t.Fatalf("not an error: %s", body)
	}
	return e.Code
}

func TestAccessFlow(t *testing.T) {
	srv := httptest.NewServer(New(store.New(), jonson.NewDebugSecret()))
	defer srv.Close()
	c := &client{t: t, srv: srv}

	var acc struct{ Account struct{ Uuid string } }
	c.call("/account/create.v1", `{"email":"alice@example.com","displayName":"Alice"}`, &acc)

	var role struct{ Role struct{ Uuid string } }
	c.call("/role/create.v1", `{"name":"auditor","permissions":["read"]}`, &role)

	assign := `{"roleUuid":"` + role.Role.Uuid + `","accountUuid":"` + acc.Account.Uuid + `","validity":{"validUntilDatetime":"2030-01-01T00:00:00Z"}}`
	var assigned struct{ Assigned *struct{ AccountUuid string } }
	c.call("/role/assign.v1", assign, &assigned)
	if assigned.Assigned == nil || assigned.Assigned.AccountUuid != acc.Account.Uuid {
		t.Fatalf("not assigned: %+v", assigned)
	}

	var list struct {
		Assignments []struct{ AccountUuid string }
		Page        struct{ Total int }
	}
	c.call("/role/list-assignments.v1", `{"roleUuid":"`+role.Role.Uuid+`"}`, &list)
	if list.Page.Total != 1 || len(list.Assignments) != 1 {
		t.Fatalf("list: %+v", list)
	}

	// the raw HTTP handler of role.http.yaml
	code, csv := c.do("GET", "/role/assignments/"+role.Role.Uuid+"/export?separator=semicolon", admin, "")
	if code != 200 || !strings.Contains(csv, role.Role.Uuid+";"+acc.Account.Uuid+";;2030-01-01T00:00:00Z") {
		t.Fatalf("export: %d %s", code, csv)
	}

	// expected business outcome: a result, not an error
	var approvalRole struct{ Role struct{ Uuid string } }
	c.call("/role/create.v1", `{"name":"admin","permissions":["admin"],"needsApproval":true}`, &approvalRole)
	var approval struct{ ApprovalRequired *struct{ Reason string } }
	c.call("/role/assign.v1", strings.Replace(assign, role.Role.Uuid, approvalRole.Role.Uuid, 1), &approval)
	if approval.ApprovalRequired == nil {
		t.Fatalf("approval required expected: %+v", approval)
	}

	for _, tc := range []struct {
		name, method, path, account, body string
		status, code                      int
	}{
		{"already assigned", "POST", "/role/assign.v1", admin, assign, 500, 21001},
		{"unknown account (in-process call)", "POST", "/role/assign.v1", admin, strings.Replace(assign, acc.Account.Uuid, admin[:35]+"9", 1), 500, 20001},
		{"unknown role", "POST", "/role/list-assignments.v1", admin, `{"roleUuid":"` + acc.Account.Uuid + `"}`, 500, 20002},
		{"malformed uuid", "POST", "/account/get-by-uuid.v1", admin, `{"uuid":"nope"}`, 400, jonson.ErrInvalidParams.Code},
		{"invalid params", "POST", "/role/create.v1", admin, `{"name":"x","permissions":["root"]}`, 400, jonson.ErrInvalidParams.Code},
		{"unknown field", "POST", "/role/create.v1", admin, `{"name":"xyz","permissions":["read"],"color":"red"}`, 400, jonson.ErrInvalidParams.Code},
		{"not logged in", "POST", "/role/create.v1", "", `{"name":"xyz","permissions":["read"]}`, 403, jonson.ErrUnauthorized.Code},
		{"export wrong method", "POST", "/role/assignments/" + role.Role.Uuid + "/export", admin, "", 405, jonson.ErrServerMethodNotAllowed.Code},
		{"export invalid uuid", "GET", "/role/assignments/nope/export", admin, "", 400, jonson.ErrInvalidParams.Code},
		{"export nil uuid", "GET", "/role/assignments/00000000-0000-0000-0000-000000000000/export", admin, "", 400, jonson.ErrInvalidParams.Code},
		{"export unknown role", "GET", "/role/assignments/" + acc.Account.Uuid + "/export", admin, "", 500, 20002},
	} {
		t.Run(tc.name, func(t *testing.T) {
			status, body := c.do(tc.method, tc.path, tc.account, tc.body)
			if status != tc.status || errCode(t, body) != tc.code {
				t.Fatalf("want %d/%d, got %d %s", tc.status, tc.code, status, body)
			}
		})
	}
}

// TestMcpDescriptions makes sure the MCP tools carry the operation descriptions of the contract, word for word
func TestMcpDescriptions(t *testing.T) {
	srv := httptest.NewServer(New(store.New(), jonson.NewDebugSecret()))
	defer srv.Close()

	body := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"` +
		jonson.McpProtocolVersion + `","io.modelcontextprotocol/clientCapabilities":{}}}}`
	req, _ := http.NewRequest("POST", srv.URL+"/mcp", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("MCP-Protocol-Version", jonson.McpProtocolVersion)
	req.Header.Set("Mcp-Method", "tools/list")
	req.Header.Set("X-Account", admin)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct {
		Result struct {
			Tools []struct{ Name, Description string }
		}
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, tool := range out.Result.Tools {
		got[tool.Name] = tool.Description
	}
	// the descriptions of api/services/access/systems/*/*.yaml
	want := map[string]string{
		"account_create_v1":        "Creates an account.",
		"account_get-by-uuid_v1":   "Returns an account by its uuid.",
		"role_create_v1":           "Creates a role with a set of permissions.",
		"role_assign_v1":           "Assigns a role to an account. Assigning a role that needs approval returns approvalRequired instead.",
		"role_list-assignments_v1": "Lists the assignments of a role.",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("tools = %v, want %v", got, want)
	}
}
