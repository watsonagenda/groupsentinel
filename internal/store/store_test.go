package store

import "testing"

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
