// Package telegram 是独立的 Telegram 操作通知模块。
//
// 配置、总开关与按操作规则保存在数据库表中。进程按 revision 热加载，
// 修改后无需重启。总开关默认开启；未配置机器人令牌或会话时跳过发送，不阻断业务。
package telegram
