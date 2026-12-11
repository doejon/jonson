package role_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/doejon/jonson"

	"github.com/doejon/jonson/internal/contract-first-example/internal/app"
	"github.com/doejon/jonson/internal/contract-first-example/internal/store"
)

// raw HTTP handlers are not callable in-process, so the test goes through the server
func TestExportAssignmentsV1(t *testing.T) {
	st := store.New()
	id := st.CreateRole("auditor", []string{"read"}, false, store.AdminUuid, 0).Uuid
	st.Assign(&store.Assignment{RoleUuid: id, AccountUuid: store.AdminUuid, ValidUntilDatetime: "2030-01-01T00:00:00Z"})
	srv := httptest.NewServer(app.New(st, jonson.NewDebugSecret()))
	defer srv.Close()

	get := func(path string) (int, string) {
		req, _ := http.NewRequest("GET", srv.URL+path, nil)
		req.Header.Set("X-Account", store.AdminUuid.String())
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}

	want := "roleUuid;accountUuid;validFromDatetime;validUntilDatetime\n" + id.String() + ";" + store.AdminUuid.String() + ";;2030-01-01T00:00:00Z\n"
	if status, body := get("/role/assignments/" + id.String() + "/export?separator=semicolon"); status != 200 || body != want {
		t.Fatalf("export: %d %q", status, body)
	}
	if status, _ := get("/role/assignments/" + unknownUuid.String() + "/export"); status != 500 {
		t.Fatalf("unknown role: %d", status)
	}
}
