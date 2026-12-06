package pagination

import (
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"
)

const testID = "11111111-1111-4111-8111-111111111111"

func TestNormalizeTimeTruncatesToPostgreSQLPrecision(t *testing.T) {
	ts := time.Date(2026, 12, 6, 10, 30, 0, 123456789, time.FixedZone("CST", 8*3600))
	got := NormalizeTime(ts)
	if got.Location() != time.UTC {
		t.Fatalf("必须归一到 UTC，实际 %v", got.Location())
	}
	if got.Nanosecond() != 123456000 {
		t.Fatalf("必须截断到微秒，实际纳秒=%d", got.Nanosecond())
	}
}

func TestFingerprintStableAndSensitive(t *testing.T) {
	a := Fingerprint("tenant-a", "active", "report")
	b := Fingerprint("tenant-a", "active", "report")
	if a != b || len(a) != 16 {
		t.Fatalf("指纹必须稳定且为 16 位十六进制，实际 %q / %q", a, b)
	}
	if a == Fingerprint("tenant-b", "active", "report") {
		t.Fatal("租户不同必须产生不同指纹")
	}
	if a == Fingerprint("tenant-a", "deleted", "report") {
		t.Fatal("状态不同必须产生不同指纹")
	}
	if Fingerprint("a", "b") == Fingerprint("b", "a") {
		t.Fatal("指纹必须区分参数顺序")
	}
}

func TestEncodeDecodeRoundTripAndBinding(t *testing.T) {
	ts := time.Date(2026, 12, 6, 10, 30, 0, 123456789, time.UTC)
	fp := Fingerprint("tenant-a", "active", "")
	raw := Encode(ts, testID, fp)

	created, id, bound, err := Decode(raw, fp)
	if err != nil {
		t.Fatalf("合法 v2 游标解码失败: %v", err)
	}
	if !bound {
		t.Fatal("v2 游标必须标记为已绑定查询条件")
	}
	if id != testID || !created.Equal(NormalizeTime(ts)) {
		t.Fatalf("解码结果不一致: id=%s time=%v", id, created)
	}
	if _, _, _, err := Decode(raw, Fingerprint("tenant-a", "deleted", "")); !errors.Is(err, ErrCursorQueryMismatch) {
		t.Fatalf("换筛选条件沿用旧游标必须被拒绝，实际 %v", err)
	}
}

func TestDecodeLegacyCursorRemainsCompatibleButUnbound(t *testing.T) {
	legacy := base64.RawURLEncoding.EncodeToString([]byte("2026-12-06T10:30:00Z" + Separator + testID))
	created, id, bound, err := Decode(legacy, Fingerprint("tenant-a"))
	if err != nil || id != testID || bound {
		t.Fatalf("v1 游标必须兼容且不标记为已绑定: err=%v id=%s bound=%v", err, id, bound)
	}
	if created.IsZero() {
		t.Fatal("v1 游标时间不得为零值")
	}
}

func TestDecodeRejectsTamperedCursors(t *testing.T) {
	fp := Fingerprint("tenant-a")
	ts := time.Date(2026, 12, 6, 10, 30, 0, 123456000, time.UTC)
	nanosecond := base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{
		CursorVersion, fp, "2026-12-06T10:30:00.123456789Z", testID,
	}, Separator)))
	wrongVersion := base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{
		"v9", fp, ts.Format(time.RFC3339Nano), testID,
	}, Separator)))
	badID := base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{
		CursorVersion, fp, ts.Format(time.RFC3339Nano), "not-a-uuid",
	}, Separator)))

	for name, raw := range map[string]string{
		"非 base64": "bad-cursor",
		"纳秒精度":     nanosecond,
		"错误版本":     wrongVersion,
		"非法 UUID":  badID,
		"缺少字段":     base64.RawURLEncoding.EncodeToString([]byte(CursorVersion + Separator + fp)),
		"非 UTC":    base64.RawURLEncoding.EncodeToString([]byte(strings.Join([]string{CursorVersion, fp, "2026-12-06T10:30:00+08:00", testID}, Separator))),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, _, err := Decode(raw, fp); !errors.Is(err, ErrInvalidCursor) && !errors.Is(err, ErrCursorQueryMismatch) {
				t.Fatalf("篡改游标必须被拒绝，实际 err=%v", err)
			}
		})
	}
}

func TestDecodeEmptyMeansFirstPage(t *testing.T) {
	created, id, bound, err := Decode("", Fingerprint("tenant-a"))
	if err != nil || !created.IsZero() || id != "" || bound {
		t.Fatalf("空游标必须表示首页: err=%v time=%v id=%q bound=%v", err, created, id, bound)
	}
}

func TestStrictDescPredicateUsesStrictInequality(t *testing.T) {
	if !strings.Contains(StrictDescPredicate, "<") || strings.Contains(StrictDescPredicate, "<=") {
		t.Fatal("DESC 排序必须使用严格小于，避免边界行重复")
	}
	if !strings.Contains(StrictDescPredicate, "id") {
		t.Fatal("排序键必须包含唯一标识 id，否则同时间戳会漏数")
	}
}
