package httpx

import (
	"encoding/base64"
	"encoding/json"

	"github.com/gin-gonic/gin"
)

// List is the collection envelope: { items, nextCursor }.
type List[T any] struct {
	Items      []T     `json:"items"`
	NextCursor *string `json:"nextCursor"`
}

// Page holds the parsed limit and decoded cursor.
type Page struct {
	Limit  int
	cursor string
}

// ParsePage reads `limit` (1..100, default 25) and `cursor`.
func ParsePage(c *gin.Context) (Page, error) {
	limit, err := QueryInt(c, "limit", 25, 1, 100)
	if err != nil {
		return Page{}, err
	}
	return Page{Limit: limit, cursor: c.Query("cursor")}, nil
}

// Decode unpacks the cursor into dst. It reports false when no cursor was supplied.
func (p Page) Decode(dst any) (bool, error) {
	if p.cursor == "" {
		return false, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(p.cursor)
	if err != nil || json.Unmarshal(raw, dst) != nil {
		return false, Invalid(Field("cursor", "invalid", "cursor is invalid or expired"))
	}
	return true, nil
}

// EncodeCursor packs the sort key of the last returned row.
func EncodeCursor(v any) *string {
	raw, _ := json.Marshal(v)
	s := base64.RawURLEncoding.EncodeToString(raw)
	return &s
}

// Paginate trims a limit+1 result set and builds the next cursor from the last kept item.
func Paginate[T any](items []T, limit int, key func(T) any) List[T] {
	out := List[T]{Items: items}
	if out.Items == nil {
		out.Items = []T{}
	}
	if len(items) > limit {
		out.Items = items[:limit]
		out.NextCursor = EncodeCursor(key(items[limit-1]))
	}
	return out
}
