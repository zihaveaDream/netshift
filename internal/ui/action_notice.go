package ui

import (
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
)

// 操作线程只提交结果，真正的浮层在所属窗口下一帧创建。每个窗口只保留最新结果。
type pendingActionNotice struct {
	toast   ui.Toast
	expires time.Time
}

// 显式区分按钮结果与后台状态：加载、定时任务和自动预检沿用 setStatus。
func (a *App) setActionStatus(window, title, status string) {
	a.setActionNotice(window, title, status, nil)
}

func (a *App) setActionNotice(window, title, status string, data any) {
	a.mu.Lock()
	a.setResultLocked(window, title, status, data)
	a.mu.Unlock()
	a.invalidateAll()
}

func (a *App) setResultLocked(window, title, status string, data any) {
	a.status = status
	if window == "" || a.closed {
		return
	}
	kind, detail := "info", status
	switch {
	case strings.HasPrefix(status, "✓"):
		kind, detail = "success", strings.TrimPrefix(status, "✓")
	case strings.HasPrefix(status, "⚠"):
		kind, detail = "warning", strings.TrimPrefix(status, "⚠")
	case strings.HasPrefix(status, "✗"):
		kind, detail = "error", strings.TrimPrefix(status, "✗")
	}
	if a.notices == nil {
		a.notices = make(map[string]pendingActionNotice)
	}
	t := actionToast(kind, title, strings.TrimSpace(detail))
	t.Data = data
	a.notices[window] = pendingActionNotice{toast: t, expires: time.Now().Add(t.Timeout)}
}

func (a *App) windowNotices(c *ui.Context, key string) {
	a.mu.Lock()
	pending, ok := a.notices[key]
	delete(a.notices, key)
	a.mu.Unlock()
	if ok && time.Now().Before(pending.expires) {
		c.AddToast(pending.toast)
	}
	networkCopyNotices(c)
}
