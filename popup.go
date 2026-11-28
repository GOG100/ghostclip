//go:build windows

package main

import (
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"unsafe"
)

type popupCmd struct {
	kind  int // 0 answer, 1 notice, 2 toggle
	name  string
	text  string
	isErr bool
}

const (
	cmdAnswer = iota
	cmdNotice
	cmdToggle
)

const (
	WM_POPUP_WAKE  = WM_APP + 1
	WM_POPUP_TIMER = 1
	ID_HIDE        = 1001
	ID_COPY        = 1002
	ID_KEY_SAVE    = 2001
	ID_KEY_CANCEL  = 2002
)

const (
	colBG     = 0x002E1E1E
	colBar    = 0x00442431
	colBorder = 0x00705B58
	colFG     = 0x00F4D6CD
	colErr    = 0x00A88BF3
	colInfo   = 0x00A1E3A6
)

type Popup struct {
	cfg      PopupSettings
	mu       sync.Mutex
	cmds     []popupCmd
	hwnd     uintptr
	hEdit    uintptr
	hHide    uintptr
	hCopy    uintptr
	font     uintptr
	brBG     uintptr
	brBar    uintptr
	brBorder uintptr
	lineH    int32
	charW    int32
	maxLines int
	ready    chan struct{}
	alive    atomic.Bool

	title     string
	answer    string
	shown     bool
	notice    string
	noticeErr bool
	visible   bool
}

func NewPopup(cfg PopupSettings) *Popup {
	return &Popup{cfg: cfg, ready: make(chan struct{})}
}

func (p *Popup) Start() {
	if !p.cfg.Enabled {
		return
	}
	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		p.run()
	}()
	<-p.ready
}

func (p *Popup) post(c popupCmd) {
	if !p.alive.Load() {
		return
	}
	p.mu.Lock()
	p.cmds = append(p.cmds, c)
	p.mu.Unlock()
	procPostMessageW.Call(p.hwnd, WM_POPUP_WAKE, 0, 0)
}

func (p *Popup) ShowAnswer(name, text string) { p.post(popupCmd{cmdAnswer, name, text, false}) }
func (p *Popup) ShowError(msg string)         { p.post(popupCmd{cmdNotice, "", msg, true}) }
func (p *Popup) ShowNotice(msg string)        { p.post(popupCmd{cmdNotice, "", msg, false}) }
func (p *Popup) Toggle()                      { p.post(popupCmd{cmdToggle, "", "", false}) }

func (p *Popup) run() {
	var readyOnce sync.Once
	markReady := func() { readyOnce.Do(func() { close(p.ready) }) }
	defer markReady()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls := utf16Ptr("GhostClipPopup")
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)

	p.brBG, _, _ = procCreateSolidBrush.Call(colBG)
	p.brBar, _, _ = procCreateSolidBrush.Call(colBar)
	p.brBorder, _, _ = procCreateSolidBrush.Call(colBorder)
	defer procDeleteObject.Call(p.brBG)
	defer procDeleteObject.Call(p.brBar)
	defer procDeleteObject.Call(p.brBorder)

	face := utf16Ptr("Consolas")
	p.font, _, _ = procCreateFontW.Call(
		uintptr(-int(p.cfg.FontSize)), 0, 0, 0, FW_NORMAL, 0, 0, 0,
		DEFAULT_CHARSET, 0, 0, 0, FF_MODERN, uintptr(unsafe.Pointer(face)))
	defer procDeleteObject.Call(p.font)

	var tm TEXTMETRIC
	hdc, _, _ := user32.NewProc("GetDC").Call(0)
	procSelectObject.Call(hdc, p.font)
	procGetTextMetricsW.Call(hdc, uintptr(unsafe.Pointer(&tm)))
	var sz SIZE
	zero := utf16Ptr("0")
	procGetTextExtentPt.Call(hdc, uintptr(unsafe.Pointer(zero)), 1, uintptr(unsafe.Pointer(&sz)))
	user32.NewProc("ReleaseDC").Call(0, hdc)

	p.lineH = tm.TmHeight
	if p.lineH < 12 {
		p.lineH = 16
	}
	p.charW = sz.Cx
	if p.charW < 4 {
		p.charW = 8
	}
	p.maxLines = int(int32(p.cfg.MaxHeight) / p.lineH)
	if p.maxLines < 3 {
		p.maxLines = 3
	}

	wc := WNDCLASSEX{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEX{})),
		LpfnWndProc:   syscall.NewCallback(p.wndProc),
		HInstance:     hInst,
		HCursor:       cursor,
		HbrBackground: p.brBorder,
		LpszClassName: cls,
	}
	if r, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc))); r == 0 {
		logf("RegisterClassExW failed: %v", err)
		return
	}

	hwnd, _, err := procCreateWindowExW.Call(
		WS_EX_TOOLWINDOW|WS_EX_TOPMOST|WS_EX_NOACTIVATE,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(utf16Ptr("GhostClip"))),
		WS_POPUP, 0, 0, uintptr(p.cfg.Width), 120, 0, 0, hInst, 0)
	if hwnd == 0 {
		logf("CreateWindowExW failed: %v", err)
		return
	}
	p.hwnd = hwnd

	p.hEdit, _, _ = procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("EDIT"))), 0,
		WS_CHILD|WS_VISIBLE|WS_VSCROLL|ES_MULTILINE|ES_AUTOVSCROLL|ES_READONLY,
		10, 34, uintptr(p.cfg.Width-20), 60, hwnd, 0, hInst, 0)
	procSendMessageW.Call(p.hEdit, 0x0030 /*WM_SETFONT*/, p.font, 1)

	p.hHide, _, _ = procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("BUTTON"))), uintptr(unsafe.Pointer(utf16Ptr("Hide answer"))),
		WS_CHILD|WS_VISIBLE|BS_OWNERDRAW, uintptr(p.cfg.Width-190), 5, 96, 22, hwnd, ID_HIDE, hInst, 0)
	p.hCopy, _, _ = procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("BUTTON"))), uintptr(unsafe.Pointer(utf16Ptr("Copy"))),
		WS_CHILD|WS_VISIBLE|BS_OWNERDRAW, uintptr(p.cfg.Width-90), 5, 80, 22, hwnd, ID_COPY, hInst, 0)
	for _, h := range []uintptr{p.hEdit, p.hHide, p.hCopy} {
		procSendMessageW.Call(h, 0x0030, p.font, 1)
	}

	p.alive.Store(true)
	defer p.alive.Store(false)
	markReady()

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}

func (p *Popup) wndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	switch msg {
	case WM_POPUP_WAKE:
		p.drain()
		return 0
	case WM_PAINT:
		p.paint(hwnd)
		return 0
	case WM_LBUTTONDOWN:
		if y := int32(hiword(lparam)); y >= 0 && y < 30 {
			procReleaseCapture.Call()
			procSendMessageW.Call(hwnd, WM_NCLBUTTONDOWN, HTCAPTION, 0)
		}
		return 0
	case WM_CTLCOLORSTATIC:
		procSetTextColor.Call(wparam, colFG)
		procSetBkColor.Call(wparam, colBG)
		return p.brBG
	case WM_CTLCOLORBTN:
		return p.brBar
	case WM_DRAWITEM:
		if lparam != 0 {
			var dis DRAWITEMSTRUCT
			procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&dis)), lparam, unsafe.Sizeof(dis))
			p.drawItem(&dis)
		}
		return 1
	case WM_COMMAND:
		switch loword(wparam) {
		case ID_HIDE:
			p.shown = false
			p.render()
		case ID_COPY:
			if p.answer != "" {
				setClipboardText(p.answer)
			}
		}
		return 0
	case WM_TIMER:
		p.notice = ""
		p.render()
		return 0
	case WM_CLOSE:
		procShowWindow.Call(hwnd, SW_HIDE)
		p.visible = false
		return 0
	case WM_DESTROY:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func (p *Popup) drain() {
	p.mu.Lock()
	cmds := p.cmds
	p.cmds = nil
	p.mu.Unlock()

	for _, c := range cmds {
		switch c.kind {
		case cmdAnswer:
			p.title = c.name
			p.answer = c.text
			p.notice = ""
			procKillTimer.Call(p.hwnd, WM_POPUP_TIMER)
			if p.cfg.AutoShow {
				p.shown = true
			} else {
				p.shown = false
				p.flash("Answer ready and copied. Press the toggle hotkey to view it.", false)
				continue
			}
		case cmdNotice:
			p.flash(c.text, c.isErr)
		case cmdToggle:
			switch {
			case p.notice != "":
				p.notice = ""
				procKillTimer.Call(p.hwnd, WM_POPUP_TIMER)
			case p.shown:
				p.shown = false
			case p.answer != "":
				p.shown = true
			default:
				p.flash("No answer yet.", false)
				continue
			}
		}
		p.render()
	}
}

func (p *Popup) flash(msg string, isErr bool) {
	p.notice = msg
	p.noticeErr = isErr
	procKillTimer.Call(p.hwnd, WM_POPUP_TIMER)
	procSetTimer.Call(p.hwnd, WM_POPUP_TIMER, uintptr(p.cfg.ErrorSeconds*1000), 0)
	p.render()
}

func (p *Popup) paint(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
	var rc RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

	bar := RECT{0, 0, rc.Right, 30}
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(&bar)), p.brBar)

	label := "GhostClip"
	if p.notice != "" {
		label = "GhostClip - notice"
	} else if p.shown && p.answer != "" {
		label = "GhostClip - " + p.title
	}
	procSetBkColor.Call(hdc, TRANSPARENT)
	procSetTextColor.Call(hdc, colFG)
	txt := utf16Ptr(label)
	box := RECT{10, 0, rc.Right - 200, 30}
	procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(txt)), ^uintptr(0),
		uintptr(unsafe.Pointer(&box)), DT_SINGLELINE|DT_VCENTER|DT_LEFT)

	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
}

func (p *Popup) drawItem(d *DRAWITEMSTRUCT) {
	if d == nil {
		return
	}
	procFillRect.Call(d.Hdc, uintptr(unsafe.Pointer(&d.RcItem)), p.brBG)
	procSetBkColor.Call(d.Hdc, TRANSPARENT)
	procSetTextColor.Call(d.Hdc, colFG)
	var buf [64]uint16
	procSendMessageW.Call(d.HwndItem, 0x000D /*WM_GETTEXT*/, 64, uintptr(unsafe.Pointer(&buf[0])))
	procDrawTextW.Call(d.Hdc, uintptr(unsafe.Pointer(&buf[0])), ^uintptr(0),
		uintptr(unsafe.Pointer(&d.RcItem)), DT_SINGLELINE|DT_VCENTER|DT_LEFT|0x0001 /*DT_CENTER*/)
}

func (p *Popup) render() {
	if p.hwnd == 0 {
		return
	}
	var lines int
	if p.notice != "" {
		p.setEditText(p.notice)
		procShowWindow.Call(p.hHide, SW_HIDE)
		procShowWindow.Call(p.hCopy, SW_HIDE)
		lines = 3
	} else if p.shown && p.answer != "" {
		p.setEditText(p.answer)
		procShowWindow.Call(p.hHide, SW_SHOW)
		procShowWindow.Call(p.hCopy, SW_SHOW)
		lines = p.countLines(p.answer)
	} else {
		procShowWindow.Call(p.hwnd, SW_HIDE)
		p.visible = false
		return
	}
	p.resize(lines)

	sw, _, _ := procGetSystemMetrics.Call(0)
	x := int(sw) - p.cfg.Width - 24
	procSetWindowPos.Call(p.hwnd, 0, uintptr(x), 48, uintptr(p.cfg.Width), uintptr(p.heightFor(lines)), 0x0004|0x0010|0x0040)
	procShowWindow.Call(p.hwnd, SW_SHOWNOACTIVATE)
	procInvalidateRect.Call(p.hwnd, 0, 1)
	p.visible = true
}

func (p *Popup) setEditText(s string) {
	t := utf16Ptr(s)
	procSetWindowTextW.Call(p.hEdit, uintptr(unsafe.Pointer(t)))
	procSendMessageW.Call(p.hEdit, 0x00B6 /*EM_SETSEL*/, 0, 0)
}

func (p *Popup) countLines(s string) int {
	cols := (p.cfg.Width - 20) / int(p.charW)
	if cols < 10 {
		cols = 10
	}
	n := 0
	for _, line := range splitLines(s) {
		c := (len([]rune(line)) + cols - 1) / cols
		if c < 1 {
			c = 1
		}
		n += c
	}
	return n
}

func (p *Popup) heightFor(lines int) int {
	if lines > p.maxLines {
		lines = p.maxLines
	}
	return int(p.lineH)*lines + 34 + 12
}

func (p *Popup) resize(lines int) {
	if lines > p.maxLines {
		lines = p.maxLines
	}
	h := p.heightFor(lines)
	var rc RECT
	procGetClientRect.Call(p.hwnd, uintptr(unsafe.Pointer(&rc)))
	procSetWindowPos.Call(p.hEdit, 0, 10, 34,
		uintptr(p.cfg.Width-20), uintptr(h-46), 0x0004)
}

// ---- API key input dialog ----

type keyPromptWin struct {
	hwnd   uintptr
	hEdit  uintptr
	brBG   uintptr
	brBar  uintptr
	hint   string
	result string
	saved  bool
}

var (
	keyPromptMu   sync.Mutex
	keyPromptOnce sync.Once
	keyPromptProc uintptr
	activePrompt  *keyPromptWin
)

func maskAPIKey(k string) string {
	if strings.TrimSpace(k) == "" {
		return "none set"
	}
	return "configured (hidden)"
}

func keyPromptWndProc(hwnd, msg, wparam, lparam uintptr) uintptr {
	kp := activePrompt
	if kp == nil {
		r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
		return r
	}
	switch msg {
	case WM_PAINT:
		var ps PAINTSTRUCT
		hdc, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		var rc RECT
		procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))

		bar := RECT{0, 0, rc.Right, 30}
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&bar)), kp.brBar)

		body := RECT{1, 30, rc.Right - 1, rc.Bottom - 1}
		procFillRect.Call(hdc, uintptr(unsafe.Pointer(&body)), kp.brBG)

		procSetBkColor.Call(hdc, TRANSPARENT)
		procSetTextColor.Call(hdc, colFG)

		title := utf16Ptr("GhostClip - Set API Key")
		tbox := RECT{12, 0, rc.Right - 12, 30}
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(title)), ^uintptr(0),
			uintptr(unsafe.Pointer(&tbox)), DT_SINGLELINE|DT_VCENTER|DT_LEFT)

		hint := utf16Ptr(kp.hint)
		hbox := RECT{14, 34, rc.Right - 14, 56}
		procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(hint)), ^uintptr(0),
			uintptr(unsafe.Pointer(&hbox)), DT_SINGLELINE|DT_VCENTER|DT_LEFT)

		procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(&ps)))
		return 0
	case WM_LBUTTONDOWN:
		if y := int32(hiword(lparam)); y >= 0 && y < 30 {
			procReleaseCapture.Call()
			procSendMessageW.Call(hwnd, WM_NCLBUTTONDOWN, HTCAPTION, 0)
		}
		return 0
	case WM_CTLCOLOREDIT, WM_CTLCOLORSTATIC:
		procSetTextColor.Call(wparam, colFG)
		procSetBkColor.Call(wparam, colBG)
		return kp.brBG
	case WM_CTLCOLORBTN:
		return kp.brBar
	case WM_DRAWITEM:
		if lparam != 0 {
			var dis DRAWITEMSTRUCT
			procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&dis)), lparam, unsafe.Sizeof(dis))
			procFillRect.Call(dis.Hdc, uintptr(unsafe.Pointer(&dis.RcItem)), kp.brBar)
			procSetBkColor.Call(dis.Hdc, TRANSPARENT)
			procSetTextColor.Call(dis.Hdc, colFG)
			var buf [64]uint16
			procSendMessageW.Call(dis.HwndItem, 0x000D /*WM_GETTEXT*/, 64, uintptr(unsafe.Pointer(&buf[0])))
			procDrawTextW.Call(dis.Hdc, uintptr(unsafe.Pointer(&buf[0])), ^uintptr(0),
				uintptr(unsafe.Pointer(&dis.RcItem)), DT_SINGLELINE|DT_VCENTER|0x0001 /*DT_CENTER*/)
		}
		return 1
	case WM_COMMAND:
		switch loword(wparam) {
		case ID_KEY_SAVE:
			kp.submit()
		case ID_KEY_CANCEL:
			procDestroyWindow.Call(hwnd)
		}
		return 0
	case WM_CLOSE:
		procDestroyWindow.Call(hwnd)
		return 0
	case WM_DESTROY:
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, msg, wparam, lparam)
	return r
}

func (kp *keyPromptWin) submit() {
	n, _, _ := procGetWindowTextLengthW.Call(kp.hEdit)
	buf := make([]uint16, n+2)
	procGetWindowTextW.Call(kp.hEdit, uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	val := strings.TrimSpace(syscall.UTF16ToString(buf))
	if val == "" {
		procSetFocus.Call(kp.hEdit)
		return
	}
	kp.result = val
	kp.saved = true
	procDestroyWindow.Call(kp.hwnd)
}

func PromptAPIKey(currentKey string) (string, bool) {
	if !keyPromptMu.TryLock() {
		return "", false
	}
	defer keyPromptMu.Unlock()

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	cls := utf16Ptr("GhostClipKeyPrompt")
	cursor, _, _ := procLoadCursorW.Call(0, IDC_ARROW)

	brBG, _, _ := procCreateSolidBrush.Call(colBG)
	brBar, _, _ := procCreateSolidBrush.Call(colBar)
	defer procDeleteObject.Call(brBG)
	defer procDeleteObject.Call(brBar)

	face := utf16Ptr("Consolas")
	font, _, _ := procCreateFontW.Call(
		^uintptr(11), 0, 0, 0, FW_NORMAL, 0, 0, 0,
		DEFAULT_CHARSET, 0, 0, 0, FF_MODERN, uintptr(unsafe.Pointer(face)))
	defer procDeleteObject.Call(font)

	keyPromptOnce.Do(func() {
		keyPromptProc = syscall.NewCallback(keyPromptWndProc)
		// Class brush outlives any single prompt dialog invocation.
		classBrush, _, _ := procCreateSolidBrush.Call(colBorder)
		wc := WNDCLASSEX{
			CbSize:        uint32(unsafe.Sizeof(WNDCLASSEX{})),
			LpfnWndProc:   keyPromptProc,
			HInstance:     hInst,
			HCursor:       cursor,
			HbrBackground: classBrush,
			LpszClassName: cls,
		}
		procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))
	})

	kp := &keyPromptWin{
		brBG:  brBG,
		brBar: brBar,
		hint:  "Paste new API key (current: " + maskAPIKey(currentKey) + "):",
	}
	activePrompt = kp
	defer func() { activePrompt = nil }()

	const w, h = 480, 142
	sw, _, _ := procGetSystemMetrics.Call(0)
	sh, _, _ := procGetSystemMetrics.Call(1)
	x := (int(sw) - w) / 2
	y := (int(sh) - h) / 2

	hwnd, _, _ := procCreateWindowExW.Call(
		WS_EX_TOOLWINDOW|WS_EX_TOPMOST,
		uintptr(unsafe.Pointer(cls)), uintptr(unsafe.Pointer(utf16Ptr("GhostClip - Set API Key"))),
		WS_POPUP, uintptr(x), uintptr(y), w, h, 0, 0, hInst, 0)
	if hwnd == 0 {
		return "", false
	}
	kp.hwnd = hwnd

	kp.hEdit, _, _ = procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("EDIT"))), 0,
		WS_CHILD|WS_VISIBLE|WS_BORDER|WS_TABSTOP|ES_AUTOHSCROLL|ES_PASSWORD,
		14, 60, w-28, 26, hwnd, 0, hInst, 0)

	hCancel, _, _ := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("BUTTON"))), uintptr(unsafe.Pointer(utf16Ptr("Cancel"))),
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_OWNERDRAW, w-184, 98, 80, 26, hwnd, ID_KEY_CANCEL, hInst, 0)

	hSave, _, _ := procCreateWindowExW.Call(0,
		uintptr(unsafe.Pointer(utf16Ptr("BUTTON"))), uintptr(unsafe.Pointer(utf16Ptr("Save"))),
		WS_CHILD|WS_VISIBLE|WS_TABSTOP|BS_OWNERDRAW, w-94, 98, 80, 26, hwnd, ID_KEY_SAVE, hInst, 0)

	for _, ctrl := range []uintptr{kp.hEdit, hCancel, hSave} {
		procSendMessageW.Call(ctrl, 0x0030 /*WM_SETFONT*/, font, 1)
	}

	procShowWindow.Call(hwnd, SW_SHOW)
	procSetForegroundWindow.Call(hwnd)
	procSetFocus.Call(kp.hEdit)

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if msg.Message == WM_KEYDOWN {
			if msg.WParam == VK_RETURN {
				kp.submit()
				continue
			}
			if msg.WParam == VK_ESCAPE {
				procDestroyWindow.Call(hwnd)
				continue
			}
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	return kp.result, kp.saved
}
