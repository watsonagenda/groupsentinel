//go:build !gui || !darwin

package desktop

// Available 报告当前构建是否含桌面窗口。
func Available() bool { return false }

// Run 在无窗口构建里不可用。
func Run(_ string, _ Options) error { return ErrNotBuilt }
