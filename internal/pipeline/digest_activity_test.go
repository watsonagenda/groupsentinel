package pipeline

import (
	"strings"
	"testing"
	"time"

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
