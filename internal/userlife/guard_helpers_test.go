package userlife

import (
	"context"
	"testing"
)

func TestCompositeCloseGuardAggregatesBlockers(t *testing.T) {
	guard := NewCompositeCloseGuard("billing",
		FuncCloseGuard{GuardName: "orders", Fn: func(context.Context, string, string) (CloseBlockers, error) {
			return CloseBlockers{Blocking: true, Items: []CloseBlockerItem{{
				Code: "open_order", Message: "存在未完成订单",
			}}}, nil
		}},
		FuncCloseGuard{GuardName: "balance", Fn: func(context.Context, string, string) (CloseBlockers, error) {
			return CloseBlockers{Blocking: true, Items: []CloseBlockerItem{{
				Code: "balance", Message: "账户仍有余额",
			}}}, nil
		}},
	)
	result, err := guard.Check(context.Background(), testTenant, testUser)
	if err != nil {
		t.Fatal(err)
	}
	if !result.Blocking || len(result.Items) != 2 {
		t.Fatalf("result=%+v", result)
	}
}

func TestFuncCloseGuardNilSafe(t *testing.T) {
	var guard FuncCloseGuard
	result, err := guard.Check(context.Background(), testTenant, testUser)
	if err != nil || result.Blocking {
		t.Fatalf("err=%v result=%+v", err, result)
	}
}
