// Package userlife 提供统一的用户账户生命周期管理。
//
// # 派生业务注销守卫
//
// 母版默认只启用最后一名 active admin 保护。订单、余额、退款等业务检查
// 由派生平台实现 CloseGuard，并在装配时注入：
//
//	store := userlife.NewPostgresStore(db,
//	    userlife.WithCloseGuards(
//	        userlife.NewCompositeCloseGuard("billing",
//	            orderGuard,
//	            balanceGuard,
//	        ),
//	    ),
//	    userlife.WithAnonymizeOnClose(cfg.Auth.AnonymizeOnClose),
//	)
//
// 也可用 FuncCloseGuard 快速适配函数。
//
// # 注销匿名化
//
// WithAnonymizeOnClose(true) 后，close_confirm 会在同一事务内脱敏联系信息并替换密码哈希。
// 默认关闭，避免影响审计可读性；开启后流水 metadata 含 anonymized=true。
package userlife
