package pipeline

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/watsonagenda/groupsentinel/internal/store"
)

func appendDigestRecord(t *testing.T, pl *Pipeline, text string, ts int64,
	kind, reason string) {
	t.Helper()
	rec := &store.Record{Source: "qq", GroupID: "g1", GroupName: "活动群",
		SenderID: "u1", SenderName: "发送者", Text: text, TS: ts}
	seq, err := pl.Store.AppendMessage(rec)
	if err != nil {
		t.Fatal(err)
	}
	if seq < 0 {
		t.Fatalf("测试消息 %q 不应被去重", text)
	}
	v := store.Verdict{Seq: seq, Importance: 2, Reason: reason, By: "llm", ActivityKind: kind}
	if err := pl.Store.AppendVerdict(v); err != nil {
		t.Fatal(err)
	}
}

func TestDigestSeparatesCheckinAndSpendActivities(t *testing.T) {
	pl := newPipelineWith(t, stubClassifier{imp: func(string) int { return 2 }})
	now := time.Now().Unix()
	appendDigestRecord(t, pl, "普通群聊补充", now, "", "值得看")
	appendDigestRecord(t, pl, "点开领红包", now+1, "direct_claim", "简单活动")
	appendDigestRecord(t, pl, "每日签到领积分", now+2, "checkin", "日常签到")
	appendDigestRecord(t, pl, "满减下单返现", now+3, "complex_spend", "要花钱")

	digest := pl.DigestText(24)
	section := "签到 / 花钱活动（最近 10 条）："
	if !strings.Contains(digest, section) {
		t.Fatalf("日报应有签到/花钱活动板块：\n%s", digest)
	}
	for _, want := range []string{"每日签到领积分", "满减下单返现"} {
		if n := strings.Count(digest, want); n != 1 {
			t.Fatalf("%s 应只在活动板块出现一次，得到 %d：\n%s", want, n, digest)
		}
	}
	if !strings.Contains(digest, "普通群聊补充") || !strings.Contains(digest, "点开领红包") {
		t.Fatalf("其它日报内容不应被移除：\n%s", digest)
	}
}

func TestDigestActivitySectionCapsAtTen(t *testing.T) {
	pl := newPipelineWith(t, stubClassifier{imp: func(string) int { return 2 }})
	now := time.Now().Unix()
	for i := 0; i < 11; i++ {
		appendDigestRecord(t, pl, fmt.Sprintf("签到活动%d", i), now+int64(i),
			"checkin", "日常签到")
	}

	digest := pl.DigestText(24)
	if n := strings.Count(digest, "签到活动"); n != 10 {
		t.Fatalf("活动板块最多展示 10 条，得到 %d：\n%s", n, digest)
	}
	if !strings.Contains(digest, "签到活动10") {
		t.Fatalf("活动板块应保留最新消息：\n%s", digest)
	}
	if strings.Contains(digest, "签到活动0") {
		t.Fatalf("活动板块应裁掉最旧消息：\n%s", digest)
	}
}

func TestDigestActivitySectionWithoutRegularDigest(t *testing.T) {
	pl := newPipelineWith(t, stubClassifier{imp: func(string) int { return 2 }})
	appendDigestRecord(t, pl, "每日签到领积分", time.Now().Unix(), "checkin", "日常签到")

	digest := pl.DigestText(24)
	if !strings.Contains(digest, "每日签到领积分") {
		t.Fatalf("只有活动时日报仍应展示活动板块：\n%s", digest)
	}
	if strings.Contains(digest, "本时段没有中等重要度的消息") {
		t.Fatalf("有活动时不得误报没有中等重要度消息：\n%s", digest)
	}
}

func TestDigestPreservesCompleteUTF8MessageWithinRuneLimit(t *testing.T) {
	pl := newPipelineWith(t, stubClassifier{imp: func(string) int { return 2 }})
	const text = "今晚有维护通知，23:00 开始，预计 30 分钟结束。"
	appendDigestRecord(t, pl, text, time.Now().Unix(), "", "值得看")

	digest := pl.DigestText(24)
	if !utf8.ValidString(digest) {
		t.Fatalf("日报必须是合法 UTF-8：%q", digest)
	}
	if strings.ContainsRune(digest, utf8.RuneError) {
		t.Fatalf("日报不得包含替换字符：%q", digest)
	}
	if !strings.Contains(digest, text) {
		t.Fatalf("不足 60 个字符的中文消息必须完整保留：\n%s", digest)
	}
}
