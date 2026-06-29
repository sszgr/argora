package web

import (
	"net/http"
	"strconv"
	"strings"
)

const defaultPageLimit = 80

type pageWindow struct {
	Start      int
	End        int
	Count      int
	Total      int
	HasMore    bool
	NextCursor string
}

func positiveQueryInt(r *http.Request, name string) int {
	value, err := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get(name)))
	if err != nil || value <= 0 {
		return 0
	}
	return value
}

func boundedQueryLimit(r *http.Request, fallback, max int) int {
	limit := positiveQueryInt(r, "limit")
	if limit == 0 {
		limit = fallback
	}
	if max > 0 && limit > max {
		limit = max
	}
	return limit
}

func paginate(total, limit int, cursor, direction string) pageWindow {
	if limit <= 0 {
		limit = defaultPageLimit
	}
	if total <= 0 {
		return pageWindow{Total: total}
	}
	pos, _ := strconv.Atoi(strings.TrimSpace(cursor))
	start, end := 0, total
	switch strings.ToLower(strings.TrimSpace(direction)) {
	case "after":
		if pos < 0 {
			pos = 0
		}
		if pos > total {
			pos = total
		}
		start = pos
		end = start + limit
		if end > total {
			end = total
		}
		return pageWindow{
			Start:      start,
			End:        end,
			Count:      end - start,
			Total:      total,
			HasMore:    end < total,
			NextCursor: cursorFor(end, total),
		}
	default:
		if pos <= 0 || pos > total {
			pos = total
		}
		end = pos
		start = end - limit
		if start < 0 {
			start = 0
		}
		return pageWindow{
			Start:      start,
			End:        end,
			Count:      end - start,
			Total:      total,
			HasMore:    start > 0,
			NextCursor: cursorFor(start, total),
		}
	}
}

func cursorFor(index, total int) string {
	if index <= 0 || index >= total {
		return ""
	}
	return strconv.Itoa(index)
}
