package store

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppendAndResume(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	seq1, err := st.AppendMessage(&Record{GroupID: "g1", SenderID: "u1", Text: "甲", TS: 100})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendMessage(&Record{GroupID: "g1", SenderID: "u1", Text: "乙", TS: 101}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendVerdict(Verdict{Seq: seq1, Importance: 3, Category: "bug", By: "llm"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendLabel(seq1, "重要"); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendRule("drop", "拉人头"); err != nil {
		t.Fatal(err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	seq3, err := st2.AppendMessage(&Record{GroupID: "g1", SenderID: "u1", Text: "丙", TS: 102})
	if err != nil {
		t.Fatal(err)
	}
	if seq3 != seq1+2 {
		t.Fatalf("重启后 seq 应从 %d 继续，得到 %d", seq1+2, seq3)
	}

	records, bySeq, err := st2.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 3 {
		t.Fatalf("应读到 3 条消息，得到 %d", len(records))
	}
	if bySeq[seq1].Importance != 3 || bySeq[seq1].Category != "bug" {
		t.Fatalf("verdict 覆盖读取失败：%+v", bySeq[seq1])
	}
	labels, err := st2.Labels()
	if err != nil || len(labels) != 1 || labels[0].Label != "重要" {
		t.Fatalf("labels 读取失败：%v %+v", err, labels)
	}
	rulesRecs, err := st2.Rules()
	if err != nil || len(rulesRecs) != 1 || rulesRecs[0].Pattern != "拉人头" {
		t.Fatalf("rules 读取失败：%v %+v", err, rulesRecs)
	}
	counts, err := st2.Counts(0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["total"] != 3 || counts["immediate"] != 1 || counts["ignored"] != 2 {
		t.Fatalf("统计不对：%+v", counts)
	}
}
func TestMalformedLinesAreSkipped(t *testing.T) {
	dir := t.TempDir()
	msgPath := filepath.Join(dir, "messages.ndjson")
	// 手写一条损坏行：既不拖垮读取，也不能被当成消息
	content := "{\"seq\":1,\"source\":\"qq\",\"group_id\":\"g1\",\"text\":\"好的\",\"ts\":100}\n" +
		"{ 这不是 JSON\n" +
		"\n" +
		"{\"seq\":9,\"source\":\"qq\",\"group_id\":\"g1\",\"text\":\"也好\",\"ts\":200}\n"
	if err := os.WriteFile(msgPath, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	records, _, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("损坏行应被跳过，读到 %d 条", len(records))
	}
	// 后续追加必须从最大 seq 之后继续，避免覆盖式冲突
	seq, err := st.AppendMessage(&Record{GroupID: "g1", Text: "续", TS: 300})
	if err != nil {
		t.Fatal(err)
	}
	if seq != 10 {
		t.Fatalf("应从最大 seq 9 之后分配，得到 %d", seq)
	}
}

func TestVerdictOverwriteOrdering(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	seq, err := st.AppendMessage(&Record{GroupID: "g1", Text: "x", TS: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.AppendVerdict(Verdict{Seq: seq, Importance: 3, Category: "第一次"}); err != nil {
		t.Fatal(err)
	}
	if err := st.AppendVerdict(Verdict{Seq: seq, Importance: 1, Category: "改判"}); err != nil {
		t.Fatal(err)
	}
	_, bySeq, err := st.ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if bySeq[seq].Importance != 1 || bySeq[seq].Category != "改判" {
		t.Fatalf("后写的判定应覆盖先写的：%+v", bySeq[seq])
	}
	counts, err := st.Counts(0)
	if err != nil {
		t.Fatal(err)
	}
	if counts["ignored"] != 1 || counts["immediate"] != 0 {
		t.Fatalf("统计应按最终判定：%+v", counts)
	}
}

func TestUidDedupeSurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	rec := &Record{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "同一条", TS: 100,
		Uid: "qq:g1:u1:100:abc"}
	seq1, err := st.AppendMessage(rec)
	if err != nil || seq1 <= 0 {
		t.Fatalf("首次应入库：%d %v", seq1, err)
	}
	seq2, err := st.AppendMessage(rec)
	if err != nil || seq2 != -1 {
		t.Fatalf("同 uid 第二次应返回 -1：%d %v", seq2, err)
	}
	// uid 缺省时按内容兜底计算
	noUID := &Record{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "兜底", TS: 200}
	if seq, err := st.AppendMessage(noUID); err != nil || seq <= 0 {
		t.Fatalf("缺省 uid 应入库：%d %v", seq, err)
	}
	if seq, err := st.AppendMessage(&Record{Source: "qq", GroupID: "g1", SenderID: "u1", Text: "兜底", TS: 200}); err != nil || seq != -1 {
		t.Fatalf("内容相同的重复投递应被去重：%d %v", seq, err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}

	// 重启后去重集合必须仍然有效（协议端重连重放场景）
	st2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer st2.Close()
	if seq, err := st2.AppendMessage(rec); err != nil || seq != -1 {
		t.Fatalf("重启后同 uid 仍应被去重：%d %v", seq, err)
	}
}

func TestMissingFilesAreTolerated(t *testing.T) {
	st, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if records, _, err := st.ReadAll(); err != nil || len(records) != 0 {
		t.Fatalf("空目录应读出空数据：%v %d", err, len(records))
	}
	if labels, err := st.Labels(); err != nil || len(labels) != 0 {
		t.Fatalf("labels 空文件应被容忍：%v", err)
	}
}
