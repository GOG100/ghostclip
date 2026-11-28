//go:build windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
	"unsafe"
)

const (
	appName   = "GhostClip"
	mutexName = `Local\GhostClipSingleton`
	stopEvent = `Local\GhostClipStopEvent`
	copyWait  = 800 * time.Millisecond
	modWait   = 2 * time.Second
)

var (
	exeDir  string
	cfgPath string
	logPath string
	logMu   sync.Mutex
	busy    sync.Mutex
	heldVKs = []uintptr{VK_SHIFT, VK_CONTROL, VK_MENU, VK_LWIN, VK_RWIN}
)

func logf(format string, args ...any) {
	logMu.Lock()
	defer logMu.Unlock()
	f, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, args...))
}

func splitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(s, "\n")
}

// ---- clipboard ----

func clipboardText() (string, bool) {
	var ok bool
	for i := 0; i < 15; i++ {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			ok = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !ok {
		return "", false
	}
	defer procCloseClipboard.Call()

	if r, _, _ := procIsClipFormat.Call(CF_UNICODETEXT); r == 0 {
		return "", false
	}
	h, _, _ := procGetClipboardData.Call(CF_UNICODETEXT)
	if h == 0 {
		return "", false
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		return "", false
	}
	defer procGlobalUnlock.Call(h)

	sz, _, _ := procGlobalSize.Call(h)
	if sz == 0 {
		return "", false
	}
	const maxClipBytes = 16 << 20
	if sz > maxClipBytes {
		sz = maxClipBytes
	}
	n := int(sz / 2)
	if n == 0 {
		return "", false
	}
	buf := make([]uint16, n)
	procRtlMoveMemory.Call(uintptr(unsafe.Pointer(&buf[0])), ptr, uintptr(n*2))
	return syscall.UTF16ToString(buf), true
}

func setClipboardText(text string) bool {
	norm := strings.ReplaceAll(text, "\r\n", "\n")
	norm = strings.ReplaceAll(norm, "\n", "\r\n")
	data := syscall.StringToUTF16(norm)

	h, _, _ := procGlobalAlloc.Call(GMEM_MOVEABLE, uintptr(len(data)*2))
	if h == 0 {
		logf("GlobalAlloc failed")
		return false
	}
	ptr, _, _ := procGlobalLock.Call(h)
	if ptr == 0 {
		procGlobalFree.Call(h)
		return false
	}
	procRtlMoveMemory.Call(ptr, uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)*2))
	procGlobalUnlock.Call(h)

	opened := false
	for i := 0; i < 15; i++ {
		if r, _, _ := procOpenClipboard.Call(0); r != 0 {
			opened = true
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if !opened {
		procGlobalFree.Call(h)
		logf("could not open clipboard for writing")
		return false
	}
	defer procCloseClipboard.Call()

	procEmptyClipboard.Call()
	if r, _, _ := procSetClipboardData.Call(CF_UNICODETEXT, h); r == 0 {
		procGlobalFree.Call(h)
		logf("SetClipboardData failed")
		return false
	}
	return true
}

// ---- synthetic input ----

func sendKey(vk uint32, up bool) {
	var flags uint32
	if up {
		flags |= KEYEVENTF_KEYUP
	}
	if vk == 0x90 {
		flags |= KEYEVENTF_EXTENDEDKEY
	}
	in := INPUT{Type: INPUT_KEYBOARD, Ki: KEYBDINPUT{Vk: uint16(vk), Flags: flags}}
	if r, _, _ := procSendInput.Call(1, uintptr(unsafe.Pointer(&in)), unsafe.Sizeof(in)); r != 1 {
		logf("SendInput failed for vk=0x%02X", vk)
	}
}

func modifiersHeld() bool {
	for _, vk := range heldVKs {
		if r, _, _ := procGetAsyncKeyState.Call(vk); int16(r) < 0 {
			return true
		}
	}
	return false
}

func waitModifiersReleased() {
	deadline := time.Now().Add(modWait)
	for time.Now().Before(deadline) {
		if !modifiersHeld() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, vk := range heldVKs {
		if r, _, _ := procGetAsyncKeyState.Call(vk); int16(r) < 0 {
			sendKey(uint32(vk), true)
		}
	}
}

func captureSelection(maxChars int) (string, string) {
	original, _ := clipboardText()
	seqBefore, _, _ := procClipSeqNum.Call()

	waitModifiersReleased()
	sendKey(VK_CONTROL, false)
	time.Sleep(10 * time.Millisecond)
	sendKey('C', false)
	sendKey('C', true)
	time.Sleep(10 * time.Millisecond)
	sendKey(VK_CONTROL, true)

	copied := false
	deadline := time.Now().Add(copyWait)
	for time.Now().Before(deadline) {
		if seq, _, _ := procClipSeqNum.Call(); seq != seqBefore {
			copied = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	selected := ""
	if copied {
		time.Sleep(50 * time.Millisecond)
		if t, ok := clipboardText(); ok {
			selected = strings.TrimSpace(t)
		}
		if original != "" && !setClipboardText(original) {
			logf("could not restore the previous clipboard text")
		}
	}

	text, source := selected, "selection"
	if text == "" {
		text, source = strings.TrimSpace(original), "clipboard"
	}
	if text == "" {
		return "", "no selected text and clipboard holds no text"
	}
	if n := utf8.RuneCountInString(text); n > maxChars {
		return "", fmt.Sprintf("%s too long (%d > %d chars)", source, n, maxChars)
	}
	return text, source
}

// ---- LED ----

func ledPulse(vk uint32, count, onMs, offMs int) {
	if vk == 0 {
		return
	}
	state := func() bool { r, _, _ := procGetAsyncKeyState.Call(uintptr(vk)); return r&1 != 0 }
	orig := state()
	for i := 0; i < count; i++ {
		sendKey(vk, false)
		sendKey(vk, true)
		time.Sleep(time.Duration(onMs) * time.Millisecond)
		sendKey(vk, false)
		sendKey(vk, true)
		if i < count-1 {
			time.Sleep(time.Duration(offMs) * time.Millisecond)
		}
	}
	if state() != orig {
		sendKey(vk, false)
		sendKey(vk, true)
	}
}

// ---- worker ----

func promptAndSaveKey(s *Settings, pop *Popup) {
	key, ok := PromptAPIKey(s.GetAPIKey())
	if !ok {
		return
	}
	if err := s.SetAPIKey(key); err != nil {
		logf("failed to save API key: %v", err)
		pop.ShowError("Failed to save API key: " + err.Error())
		ledPulse(ledVK[s.LedKey], 3, 70, 70)
		return
	}
	logf("API key updated and saved to config.json")
	pop.ShowNotice("API key updated.")
	ledPulse(ledVK[s.LedKey], 1, 180, 0)
}

func process(s *Settings, spec HotkeySpec, pop *Popup) {
	defer busy.Unlock()
	logf("hotkey %s (%s) triggered", spec.Shortcut, spec.Name)

	text, source := captureSelection(s.MaxInputChars)
	if text == "" {
		logf("aborting: %s", source)
		pop.ShowError("Nothing sent: " + source)
		ledPulse(ledVK[s.LedKey], 3, 70, 70)
		return
	}
	logf("captured %d chars from %s", utf8.RuneCountInString(text), source)

	start := time.Now()
	answer, errMsg := queryLLM(s, spec.Prompt, text)
	if answer == "" {
		logf("LLM request failed or returned empty; clipboard untouched")
		pop.ShowError(errMsg)
		ledPulse(ledVK[s.LedKey], 3, 70, 70)
		return
	}

	copied := setClipboardText(answer)
	pop.ShowAnswer(spec.Name, answer)
	if !copied {
		logf("failed to write answer to clipboard")
		ledPulse(ledVK[s.LedKey], 3, 70, 70)
		return
	}
	logf("answer (%d chars) copied in %.2fs", utf8.RuneCountInString(answer), time.Since(start).Seconds())
	ledPulse(ledVK[s.LedKey], 1, 180, 0)
}

// ---- message loop ----

func runLoop(s *Settings, pop *Popup, stopH uintptr) int {
	registered := map[uintptr]HotkeySpec{}
	defer func() {
		for id := range registered {
			procUnregisterHotKey.Call(0, id)
		}
	}()

	for i, spec := range s.Hotkeys {
		id := uintptr(i + 1)
		if r, _, err := procRegisterHotKey.Call(0, id, uintptr(spec.Mods|MOD_NOREPEAT), uintptr(spec.Vk)); r == 0 {
			logf("cannot register %s: %v (1409 = already used)", spec.Shortcut, err)
			continue
		}
		registered[id] = spec
		logf("registered %s (%s)", spec.Shortcut, spec.Name)
	}
	if len(registered) == 0 {
		logf("no hotkeys could be registered")
		return 1
	}

	var msg MSG
	handles := [1]uintptr{stopH}
	for {
		r, _, _ := procMsgWaitMulti.Call(1, uintptr(unsafe.Pointer(&handles[0])), 0, 250, QS_ALLINPUT)
		switch r {
		case WAIT_OBJECT_0:
			logf("stop event signalled")
			return 0
		}
		for {
			ok, _, _ := procPeekMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, PM_REMOVE)
			if ok == 0 {
				break
			}
			if msg.Message == WM_QUIT {
				return 0
			}
			if msg.Message == WM_HOTKEY {
				spec, found := registered[msg.WParam]
				if !found {
					continue
				}
				if spec.Toggle {
					pop.Toggle()
					continue
				}
				if spec.SetKey {
					go promptAndSaveKey(s, pop)
					continue
				}
				if !busy.TryLock() {
					logf("hotkey %s ignored: request in flight", spec.Shortcut)
					continue
				}
				go process(s, spec, pop)
			}
			procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
			procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
		}
	}
}

// ---- entry ----

func main() {
	exe, _ := os.Executable()
	exeDir = filepath.Dir(exe)
	cfgPath = filepath.Join(exeDir, "config.json")
	logPath = filepath.Join(exeDir, "ghostclip.log")

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "--stop":
			os.Exit(stopRunning())
		case "--set-key":
			os.Exit(runSetKeyCLI())
		}
	}

	procSetProcessDPI.Call(^uintptr(0)) // -1: per-monitor v2
	procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr(mutexName))))
	if err := syscall.GetLastError(); err == syscall.Errno(ERROR_ALREADY_EXISTS) {
		say("already running")
		return
	}

	s, err := loadSettings(cfgPath)
	if err != nil {
		logf("config error: %v", err)
		say("config error: " + err.Error())
		return
	}

	if s.GetAPIKey() == "" {
		key, ok := PromptAPIKey("")
		if !ok || s.SetAPIKey(key) != nil {
			logf("no API key configured; exiting")
			say("no API key configured")
			return
		}
	}

	stopH, _, _ := procCreateEventW.Call(0, 0, 0, uintptr(unsafe.Pointer(utf16Ptr(stopEvent))))
	logf("%s (Go) starting: model=%s fallbacks=%v hotkeys=%d", appName, s.Model, s.Fallbacks, len(s.Hotkeys))

	pop := NewPopup(s.Popup)
	pop.Start()

	os.Exit(runLoop(s, pop, stopH))
}

func runSetKeyCLI() int {
	procSetProcessDPI.Call(^uintptr(0))
	s, err := loadSettings(cfgPath)
	if err != nil {
		s = &Settings{Path: cfgPath}
	}
	key, ok := PromptAPIKey(s.GetAPIKey())
	if !ok {
		return 0
	}
	if err := s.SetAPIKey(key); err != nil {
		say("failed to save API key: " + err.Error())
		return 1
	}
	say("API key saved to config.json")
	return 0
}

func say(msg string) {
	procAttachConsole.Call(^uintptr(0) - 1) // ATTACH_PARENT_PROCESS
	if f, err := os.OpenFile("CONOUT$", os.O_WRONLY, 0); err == nil {
		fmt.Fprintln(f, msg)
		f.Close()
	}
}

func stopRunning() int {
	h, _, _ := procOpenEventW.Call(0x0002 /*EVENT_MODIFY_STATE*/, 0, uintptr(unsafe.Pointer(utf16Ptr(stopEvent))))
	if h == 0 {
		say("GhostClip is not running")
		return 0
	}
	procSetEvent.Call(h)
	say("stopping GhostClip")
	return 0
}
