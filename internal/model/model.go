// Package model 定义流水线内传递的共享类型。
package model

// Message 是归一化后的群消息事件。
type Message struct {
	Source     string `json:"source"`
	GroupID    string `json:"group_id"`
	GroupName  string `json:"group_name"`
	SenderID   string `json:"sender_id"`
	SenderName string `json:"sender_name"`
	Text       string `json:"text"`
	TS         int64  `json:"ts"`
	Seq        int64  `json:"seq"` // 入库序号，用于命令引用
}
