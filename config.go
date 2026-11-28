//go:build windows

package main

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type HotkeySpec struct {
	Shortcut string
	Name     string
	Prompt   string
	Mods     uint32
	Vk       uint32
	Toggle   bool
	SetKey   bool
}

type PopupSettings struct {
	Enabled      bool
	AutoShow     bool
	Width        int
	MaxHeight    int
	FontSize     int
	ErrorSeconds float64
	ToggleKey    string
}

type Settings struct {
	mu            sync.RWMutex
	Path          string
	modTime       time.Time
	BaseURL       string
	APIKey        string
	Model         string
	Fallbacks     []string
	MaxInputChars int
	TimeoutSec    float64
	LedKey        string
	SetKeyHotkey  string
	Popup         PopupSettings
	Hotkeys       []HotkeySpec
}

const placeholderKey = "YOUR_GEMINI_API_KEY"

var modMap = map[string]uint32{
	"shift": MOD_SHIFT, "alt": MOD_ALT, "ctrl": MOD_CONTROL,
	"control": MOD_CONTROL, "super": MOD_WIN, "win": MOD_WIN,
}

var ledVK = map[string]uint32{"numlock": 0x90, "capslock": 0x14, "scrolllock": 0x91}

func (s *Settings) GetAPIKey() string {
	s.mu.RLock()
	path := s.Path
	lastMod := s.modTime
	key := s.APIKey
	s.mu.RUnlock()

	if path != "" {
		if info, err := os.Stat(path); err == nil && info.ModTime().After(lastMod) {
			if blob, err := os.ReadFile(path); err == nil {
				var partial struct {
					APIKey string `json:"api_key"`
				}
				if json.Unmarshal(blob, &partial) == nil {
					if diskKey := strings.TrimSpace(partial.APIKey); diskKey != "" && diskKey != placeholderKey {
						s.mu.Lock()
						s.APIKey = diskKey
						s.modTime = info.ModTime()
						s.mu.Unlock()
						return diskKey
					}
				}
			}
		}
	}
	return key
}

func (s *Settings) SetAPIKey(newKey string) error {
	newKey = strings.TrimSpace(newKey)
	if newKey == "" {
		return fmt.Errorf("API key cannot be empty")
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	rawMap := map[string]any{}
	if blob, err := os.ReadFile(s.Path); err == nil {
		_ = json.Unmarshal(blob, &rawMap)
	}
	rawMap["api_key"] = newKey

	out, err := json.MarshalIndent(rawMap, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')

	if err := os.WriteFile(s.Path, out, 0o600); err != nil {
		return err
	}
	s.APIKey = newKey
	if info, err := os.Stat(s.Path); err == nil {
		s.modTime = info.ModTime()
	}
	return nil
}

func parseShortcut(s string) (uint32, uint32, error) {
	tokens := strings.Split(strings.ToLower(strings.ReplaceAll(s, " ", "")), "+")
	if len(tokens) < 2 {
		return 0, 0, fmt.Errorf("shortcut %q needs a modifier and a key", s)
	}
	keyTok := tokens[len(tokens)-1]
	if keyTok == "" {
		return 0, 0, fmt.Errorf("shortcut %q is missing a key", s)
	}
	var mods uint32
	for _, t := range tokens[:len(tokens)-1] {
		m, ok := modMap[t]
		if !ok {
			return 0, 0, fmt.Errorf("unknown modifier %q in %q", t, s)
		}
		mods |= m
	}
	var vk uint32
	switch {
	case len(keyTok) == 1 && keyTok >= "0" && keyTok <= "z":
		vk = uint32(strings.ToUpper(keyTok)[0])
	case len(keyTok) >= 2 && keyTok[0] == 'f':
		var n int
		if _, err := fmt.Sscanf(keyTok[1:], "%d", &n); err == nil && n >= 1 && n <= 12 {
			vk = uint32(0x70 + n - 1)
		}
	}
	if vk == 0 {
		scan, _, _ := procVkKeyScanW.Call(uintptr(rune(keyTok[0])))
		if int16(scan) == -1 {
			return 0, 0, fmt.Errorf("key %q not on this layout", keyTok)
		}
		vk = uint32(scan & 0xFF)
	}
	return mods, vk, nil
}

func loadSettings(path string) (*Settings, error) {
	blob, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var raw struct {
		BaseURL       string          `json:"base_url"`
		APIKey        string          `json:"api_key"`
		Model         string          `json:"model"`
		Fallbacks     []string        `json:"model_fallbacks"`
		MaxInputChars int             `json:"max_input_chars"`
		TimeoutSec    float64         `json:"timeout_seconds"`
		LedKey        json.RawMessage `json:"led_key"`
		WinLedKey     string          `json:"win_led_key"`
		SetKeyHotkey  string          `json:"set_key_hotkey"`
		Popup         struct {
			Enabled      *bool   `json:"enabled"`
			AutoShow     *bool   `json:"auto_show"`
			Width        int     `json:"width"`
			MaxHeight    int     `json:"max_height"`
			FontSize     int     `json:"font_size"`
			ErrorSeconds float64 `json:"error_seconds"`
			ToggleKey    string  `json:"toggle_hotkey"`
		} `json:"popup"`
		Hotkeys map[string]struct {
			Name   string `json:"name"`
			Prompt string `json:"system_prompt"`
		} `json:"hotkeys"`
	}
	if err := json.Unmarshal(blob, &raw); err != nil {
		return nil, err
	}

	key := strings.TrimSpace(raw.APIKey)
	if key == "" || key == placeholderKey {
		key = strings.TrimSpace(os.Getenv("GHOSTCLIP_API_KEY"))
	}
	if key == placeholderKey {
		key = ""
	}
	if raw.BaseURL == "" || raw.Model == "" {
		return nil, fmt.Errorf("config.json: base_url and model are required")
	}
	if err := validateBaseURL(raw.BaseURL); err != nil {
		return nil, fmt.Errorf("config.json: %w", err)
	}
	if len(raw.Hotkeys) == 0 {
		return nil, fmt.Errorf("config.json: hotkeys must be a non-empty object")
	}

	s := &Settings{
		Path:          path,
		BaseURL:       strings.TrimRight(raw.BaseURL, "/"),
		APIKey:        key,
		Model:         raw.Model,
		Fallbacks:     raw.Fallbacks,
		MaxInputChars: raw.MaxInputChars,
		TimeoutSec:    raw.TimeoutSec,
	}
	if info, err := os.Stat(path); err == nil {
		s.modTime = info.ModTime()
	}
	if s.MaxInputChars <= 0 {
		s.MaxInputChars = 8000
	}
	if s.TimeoutSec <= 0 {
		s.TimeoutSec = 60
	}

	// win_led_key wins; otherwise accept led_key as a string or an array of candidates.
	led := strings.ToLower(strings.TrimSpace(raw.WinLedKey))
	if led == "" && len(raw.LedKey) > 0 {
		var one string
		var many []string
		if json.Unmarshal(raw.LedKey, &one) == nil {
			led = strings.ToLower(strings.TrimSpace(one))
		} else if json.Unmarshal(raw.LedKey, &many) == nil {
			for _, c := range many {
				if _, ok := ledVK[strings.ToLower(c)]; ok {
					led = strings.ToLower(c)
					break
				}
			}
		}
	}
	if _, ok := ledVK[led]; !ok {
		led = ""
	}
	s.LedKey = led

	s.Popup.Enabled = raw.Popup.Enabled == nil || *raw.Popup.Enabled
	s.Popup.AutoShow = raw.Popup.AutoShow == nil || *raw.Popup.AutoShow
	s.Popup.Width = orDefault(raw.Popup.Width, 520)
	s.Popup.MaxHeight = orDefault(raw.Popup.MaxHeight, 360)
	s.Popup.FontSize = orDefault(raw.Popup.FontSize, 12)
	if raw.Popup.ErrorSeconds > 0 {
		s.Popup.ErrorSeconds = raw.Popup.ErrorSeconds
	} else {
		s.Popup.ErrorSeconds = 3
	}
	s.Popup.ToggleKey = raw.Popup.ToggleKey
	if s.Popup.ToggleKey == "" {
		s.Popup.ToggleKey = "shift+alt+z"
	}

	seen := map[[2]uint32]bool{}
	for shortcut, entry := range raw.Hotkeys {
		if entry.Prompt == "" {
			return nil, fmt.Errorf("config.json: hotkey %q needs system_prompt", shortcut)
		}
		mods, vk, err := parseShortcut(shortcut)
		if err != nil {
			return nil, err
		}
		if seen[[2]uint32{mods, vk}] {
			return nil, fmt.Errorf("config.json: duplicate hotkey %q", shortcut)
		}
		seen[[2]uint32{mods, vk}] = true
		name := entry.Name
		if name == "" {
			name = shortcut
		}
		s.Hotkeys = append(s.Hotkeys, HotkeySpec{shortcut, name, entry.Prompt, mods, vk, false, false})
	}
	if s.Popup.Enabled {
		mods, vk, err := parseShortcut(s.Popup.ToggleKey)
		if err != nil {
			return nil, err
		}
		if seen[[2]uint32{mods, vk}] {
			return nil, fmt.Errorf("config.json: popup.toggle_hotkey %q conflicts with another hotkey", s.Popup.ToggleKey)
		}
		seen[[2]uint32{mods, vk}] = true
		s.Hotkeys = append(s.Hotkeys, HotkeySpec{s.Popup.ToggleKey, "Toggle answer", "", mods, vk, true, false})
	}

	setKeyShortcut := strings.TrimSpace(raw.SetKeyHotkey)
	if setKeyShortcut == "" {
		setKeyShortcut = "ctrl+alt+k"
	}
	if strings.ToLower(setKeyShortcut) != "none" && strings.ToLower(setKeyShortcut) != "disabled" {
		mods, vk, err := parseShortcut(setKeyShortcut)
		if err != nil {
			return nil, err
		}
		if seen[[2]uint32{mods, vk}] {
			return nil, fmt.Errorf("config.json: set_key_hotkey %q conflicts with another hotkey", setKeyShortcut)
		}
		seen[[2]uint32{mods, vk}] = true
		s.SetKeyHotkey = setKeyShortcut
		s.Hotkeys = append(s.Hotkeys, HotkeySpec{setKeyShortcut, "Set API Key", "", mods, vk, false, true})
	}

	return s, nil
}

func validateBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		return fmt.Errorf("invalid base_url %q", raw)
	}
	switch strings.ToLower(u.Scheme) {
	case "https":
		return nil
	case "http":
		host := strings.ToLower(u.Hostname())
		if host == "localhost" || host == "127.0.0.1" || host == "::1" {
			return nil
		}
		return fmt.Errorf("base_url must use https:// for non-local hosts (%q)", raw)
	default:
		return fmt.Errorf("base_url scheme %q is not supported (use https://)", u.Scheme)
	}
}

func orDefault(v, def int) int {
	if v > 0 {
		return v
	}
	return def
}
