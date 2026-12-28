package ui

import (
	"bytes"
	"encoding/json"
	"time"

	fw "netshift/internal/firewall"
)

// 打开时冻结原记录。刷新只核对完整的历史列表，不以当前页、筛选结果或正在加载的空列表判断移除。
type fwHistSource struct {
	snap                   fw.Snapshot
	dir                    string
	loaded                 bool
	serial                 uint64
	at                     time.Time
	listed, checkedPreview *fw.Snapshot
	invalid                string
}

func (h *fwHistoryState) findSnapshot(id string) *fw.Snapshot {
	for i := range h.items {
		if h.items[i].ID == id {
			return &h.items[i]
		}
	}
	return nil
}

func (a *App) fwHistFreezeSource(snap fw.Snapshot) *fwHistSource {
	frozen, err := fw.Clone(snap)
	if err != nil {
		a.fwDetails("备份不可用", "复制备份内容失败："+err.Error())
		return nil
	}
	h := &a.fw.history
	source := &fwHistSource{snap: frozen, loaded: h.loaded, serial: h.serial, at: h.at, listed: h.findSnapshot(snap.ID)}
	if a.store != nil {
		source.dir = a.store.Dir
	}
	return source
}

// 与已校验的快照使用相同的持久化内容比较，包含步骤、结果、标签和撤销状态，不只比较编号和时间。
func fwHistSameSnapshot(first, second fw.Snapshot) bool {
	left, err := json.Marshal(first)
	if err != nil {
		return false
	}
	right, err := json.Marshal(second)
	return err == nil && bytes.Equal(left, right)
}

func (s *fwHistSource) problem(a *App) string {
	if s == nil {
		return ""
	}
	if s.invalid != "" {
		return s.invalid
	}
	if a.store == nil || a.store.Dir != s.dir {
		s.invalid = "数据目录已切换，已保留原备份内容。请重新打开备份。"
		return s.invalid
	}
	h := &a.fw.history
	if h.err != "" {
		return "备份列表读取失败，已保留原内容。请重新读取后再操作。"
	}
	if !h.loaded || h.loading {
		return ""
	}
	// 每次成功读取替换完整列表。只在换代时比较大快照，普通重绘不序列化。
	current := h.findSnapshot(s.snap.ID)
	if s.loaded && s.serial == h.serial && s.at.Equal(h.at) && current == s.listed {
		return ""
	}
	s.loaded, s.serial, s.at, s.listed = true, h.serial, h.at, current
	switch {
	case current == nil:
		s.invalid = "原备份已移除，当前窗口保留原内容。请返回列表重新选择。"
		for _, issue := range h.issues {
			if issue.ID == s.snap.ID {
				s.invalid = "原备份校验失败，已暂停相关操作。请返回列表查看原因。"
				break
			}
		}
	case !fwHistSameSnapshot(s.snap, *current):
		s.invalid = "原备份已变更，当前窗口保留原内容。请重新打开备份。"
	}
	return s.invalid
}

// 预览位于计划上层时，继续校验原始来源。独立请求和其他类型的预览不使用历史窗口状态。
func (a *App) fwHistoryOriginProblem(sess *fwChangeSession) string {
	s := a.fw.history.planSource
	if s == nil || sess == nil || sess.req.ParentID == "" || sess.req.ParentID != s.snap.ID ||
		(sess.req.Kind != fw.Restore && sess.req.Kind != fw.Undo) {
		return ""
	}
	if problem := s.problem(a); problem != "" {
		return problem
	}
	if sess.origSnapErr != "" {
		return "原备份读取失败，预览已失效。请返回列表重新读取。"
	}
	if sess.origSnap != nil && sess.origSnap != s.checkedPreview {
		s.checkedPreview = sess.origSnap
		if !fwHistSameSnapshot(s.snap, *sess.origSnap) {
			s.invalid = "原备份已变更，预览已失效。请返回列表重新核对。"
		}
	}
	return s.invalid
}
