package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

type sample struct {
	Name     string `json:"name" binding:"required,max=5"`
	Currency string `json:"currency" binding:"required,currency"`
	Date     string `json:"date" binding:"omitempty,date"`
}

func bind(body string) error {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	var s sample
	return BindJSON(c, &s)
}

func TestBindJSONReportsFieldErrorsByJSONName(t *testing.T) {
	err := bind(`{"name":"toolong","currency":"usd","date":"2026-02-30"}`)
	e, ok := err.(*Error)
	if !ok || e.Status != 422 || len(e.Fields) != 3 {
		t.Fatalf("unexpected %v", err)
	}
	fields := map[string]bool{}
	for _, f := range e.Fields {
		fields[f.Field] = true
	}
	if !fields["name"] || !fields["currency"] || !fields["date"] {
		t.Fatalf("field names should use JSON names: %+v", e.Fields)
	}
	if err := bind(`{"name":"ok","currency":"USD","extra":1}`); err == nil || err.(*Error).Fields[0].Code != "unknown_field" {
		t.Fatalf("unknown fields must be rejected: %v", err)
	}
	if err := bind(`{`); err == nil || err.(*Error).Status != 400 {
		t.Fatalf("malformed JSON is 400: %v", err)
	}
	if err := bind(`{"name":"ok","currency":"EUR"}`); err != nil {
		t.Fatal(err)
	}
}

func TestPaginateBuildsCursorFromLastKeptItem(t *testing.T) {
	out := Paginate([]int{1, 2, 3}, 2, func(i int) any { return map[string]int{"v": i} })
	if len(out.Items) != 2 || out.NextCursor == nil {
		t.Fatalf("unexpected %+v", out)
	}
	p := Page{Limit: 2, cursor: *out.NextCursor}
	var cur map[string]int
	if ok, err := p.Decode(&cur); !ok || err != nil || cur["v"] != 2 {
		t.Fatalf("cursor round trip: %v %v %v", ok, err, cur)
	}
	if out := Paginate([]int{}, 2, func(i int) any { return i }); out.Items == nil || out.NextCursor != nil {
		t.Fatal("empty page must have empty items and no cursor")
	}
	bad := Page{Limit: 2, cursor: "!!"}
	if _, err := bad.Decode(&cur); err == nil {
		t.Fatal("invalid cursor must fail")
	}
}
