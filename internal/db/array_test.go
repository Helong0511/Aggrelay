package db

import (
	"database/sql/driver"
	"testing"
)

func TestTextArrayValue(t *testing.T) {
	cases := []struct {
		name string
		in   TextArray
		want string
	}{
		{name: "空数组", in: TextArray{}, want: `{}`},
		{name: "普通角色", in: TextArray{"admin", "member"}, want: `{"admin","member"}`},
		{name: "中文与路径转义", in: TextArray{`a"b`, `c\d`, `/api/v1/用户`}, want: `{"a\"b","c\\d","/api/v1/用户"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.in.Value()
			if err != nil {
				t.Fatalf("Value: %v", err)
			}
			if got != tc.want {
				t.Fatalf("Value = %q, want %q", got, tc.want)
			}
			var _ driver.Value = got
		})
	}
	if _, err := (TextArray{"bad\x00role"}).Value(); err == nil {
		t.Fatal("含 NUL 字节的元素应被拒绝")
	}
}
