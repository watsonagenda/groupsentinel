// Package model 定义流水线内传递的共享类型。
package model

import (
	"fmt"
	"hash/crc32"
)

// Message 是归一化后的群消息事件。
type Message struct {
	Source       string `json:"source"`
	GroupID      string `json:"group_id"`
	GroupName    string `json:"group_name"`
	SenderID     string `json:"sender_id"`
	SenderName   string `json:"sender_name"`
	Text         string `json:"text"`
	AtMe         bool   `json:"at_me,omitempty"` // 是否 @ 了机器人账号
	TS           int64  `json:"ts"`
	Seq          int64  `json:"seq"`                     // 入库序号，用于命令引用
	Uid          string `json:"uid"`                     // 幂等键，协议端重放时去重
	TrainSession string `json:"train_session,omitempty"` // 入库时命中的训练会话 ID（空=常规运行）
}

// UID 构造幂等键。协议端重连重放的是同一批事件（相同来源/群/发送者/时间/内容），
// 用它们做键可以滤掉重复投递。
func UID(source, groupID, senderID string, ts int64, text string) string {
	return fmt.Sprintf("%s:%s:%s:%d:%d", source, groupID, senderID, ts, crc32.ChecksumIEEE([]byte(text)))
}
