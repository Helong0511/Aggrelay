package api

import (
	"encoding/base64"
	"errors"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/google/uuid"

	"aggrelay/internal/pagination"
)

func TestListCursorBindingRejectsChangedFilters(t *testing.T) {
	baseReq := httptest.NewRequest("GET", "/api/v1/files?status=active", nil)
	fp := listCursorFingerprint("files", "", "", listQueryFilters(baseReq)...)
	cursor := encodeListCursor(time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC), uuid.NewString(), fp)

	if err := assertListCursorBinding(httptest.NewRequest("GET", "/api/v1/files?status=active&cursor="+cursor, nil),
		listCursorFingerprint("files", "", "", listQueryFilters(baseReq)...)); err != nil {
		t.Fatalf("相同查询条件应允许续读: %v", err)
	}

	changed := httptest.NewRequest("GET", "/api/v1/files?status=deleted&cursor="+cursor, nil)
	changedFP := listCursorFingerprint("files", "", "", listQueryFilters(changed)...)
	if err := assertListCursorBinding(changed, changedFP); !errors.Is(err, pagination.ErrCursorQueryMismatch) {
		t.Fatalf("换筛选条件沿用旧游标必须拒绝，实际 %v", err)
	}

	otherScope := httptest.NewRequest("GET", "/api/v1/tasks?status=active&cursor="+cursor, nil)
	if err := assertListCursorBinding(otherScope,
		listCursorFingerprint("tasks", "", "", listQueryFilters(otherScope)...)); !errors.Is(err, pagination.ErrCursorQueryMismatch) {
		t.Fatalf("跨接口复用游标必须拒绝，实际 %v", err)
	}
}

func TestListCursorBindingAcceptsLegacyAndEmptyCursor(t *testing.T) {
	req := httptest.NewRequest("GET", "/api/v1/files", nil)
	fp := listCursorFingerprint("files", "", "", listQueryFilters(req)...)
	if err := assertListCursorBinding(req, fp); err != nil {
		t.Fatalf("首页无游标必须通过: %v", err)
	}
	legacyCursor := base64.RawURLEncoding.EncodeToString(
		[]byte("2026-12-06T10:00:00Z" + pagination.Separator + uuid.NewString()))
	if _, _, err := decodeListCursor(legacyCursor, fp); err != nil {
		t.Fatalf("v1 历史游标必须保持兼容，实际 %v", err)
	}
}

func TestEncodeListCursorNormalizesNanoseconds(t *testing.T) {
	id := uuid.NewString()
	ts := time.Date(2026, 12, 6, 10, 0, 0, 123456789, time.UTC)
	fp := pagination.Fingerprint("files")
	created, gotID, err := decodeListCursor(encodeListCursor(ts, id, fp), fp)
	if err != nil {
		t.Fatalf("归一化游标解码失败: %v", err)
	}
	if gotID != id || created.Nanosecond() != 123456000 {
		t.Fatalf("游标时间必须截断到 PG 微秒精度，实际 id=%s ns=%d", gotID, created.Nanosecond())
	}
}
