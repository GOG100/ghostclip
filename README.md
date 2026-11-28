# GhostClip (Windows)

A lightweight, dependency-free Go background utility for Windows that sends your highlighted text to an OpenAI-compatible LLM endpoint (Gemini by default), shows the result in a minimal floating popup, and copies the answer to your clipboard.

> **Platform Scope**: GhostClip's runtime targets **Windows 10/11** exclusively via native Win32 APIs (`win32.go`). Running natively on Linux is not implemented.

## Features

- **Global hotkeys**: Trigger custom LLM prompts from any Windows application.
- **Floating answer popup**: Non-stealing dark Win32 popup (`Shift+Alt+P` to toggle, draggable by the title bar, with quick `Copy` and `Hide answer` buttons).
- **Keyboard LED feedback**: Pulses `NumLock`, `CapsLock`, or `ScrollLock` once on success or three times on error.
- **Zero external Go dependencies**: Built strictly on the Go standard library and Win32 system DLLs.
- **In-app masked API key prompt**: First-run and `Ctrl+Alt+K` dialogs mask pasted API keys on screen.

## Security & Privacy Highlights

- **No telemetry or analytics**: Only outbound request is `POST <base_url>/chat/completions`.
- **HTTPS enforced**: Remote endpoints must use `https://` (TLS 1.2+); `http://` is restricted to loopback addresses (`localhost`, `127.0.0.1`, `::1`).
- **Clipboard fallback**: If no text is highlighted when you press a hotkey, GhostClip sends the current clipboard text. Read [PRIVACY.md](PRIVACY.md) before daily use.
- **Command hotkey caution**: The default `Ctrl+Alt+B` prompt generates raw shell commands/code and copies them to your clipboard—always inspect generated commands before executing them, especially when querying untrusted text.

## Prerequisites

- **Target runtime**: Windows 10 or Windows 11 (x64)
- **Build toolchain**: [Go 1.22+](https://go.dev/dl/)
- **API key**: A Google Gemini API key (or any OpenAI-compatible API key)
- **LED**: A keyboard with either CapsLock, NumLock, ScrollLock LED.

---

## Installation (Windows)

Install into a private directory under your user profile (for example `%USERPROFILE%\Apps\GhostClip`), not a shared multi-user folder.
**Make sure you have Go. You can download from here https://go.dev/dl/**

1. **Clone the repository and create your local config**:

   ```bat
   git clone https://github.com/GOG100/ghostclip.git
   cd ghostclip
   copy config.example.json config.json
   ```

2. **Build `GhostClip.exe`**:

   ```bat
   build.bat
   ```

   This runs `go build -trimpath -ldflags "-H windowsgui -s -w" -o GhostClip.exe .` with no console window.

3. **Provide your API key** (choose one method):
   - **Recommended (environment variable — keeps key out of `config.json`)**:

     ```powershell
     [Environment]::SetEnvironmentVariable("GHOSTCLIP_API_KEY", "your-api-key", "User")
     ```

     Reopen your terminal or sign out/in so GUI processes inherit it.

   - **Via GhostClip dialog (writes to `config.json`)**:

     ```bat
     GhostClip.exe --set-key
     ```

4. **Run setup (optional sign-in autostart) and launch**:

   ```bat
   install_ghostclip_windows.bat
   ```

   Or launch `GhostClip.exe` directly without registering startup.

### Stopping & Uninstalling (Windows)

- **Stop the background process**:

  ```bat
  GhostClip.exe --stop
  ```

- **Remove sign-in autostart** (if enabled during install):

  ```bat
  reg delete "HKCU\Software\Microsoft\Windows\CurrentVersion\Run" /v GhostClip /f
  ```

- Delete the installation directory to completely remove `GhostClip.exe`, `config.json`, and `ghostclip.log`.

---

## Default Hotkeys

| Hotkey        | Action                                   |
| :------------ | :--------------------------------------- |
| `Ctrl+Alt+A`  | Answer / Solve selected text directly    |
| `Ctrl+Alt+T`  | Translate Hebrew ↔ English               |
| `Ctrl+Alt+B`  | Generate raw shell command or code       |
| `Shift+Alt+P` | Show / hide the popup window             |
| `Ctrl+Alt+K`  | Open masked dialog to update the API key |

All hotkeys, prompts, popup dimensions, and models can be customized in `config.json`.

## Configuration Reference

See [config.example.json](config.example.json) for a full example:

- `base_url`: OpenAI-compatible API base URL (`https://` required for non-local hosts).
- `api_key`: Optional if `GHOSTCLIP_API_KEY` is set in your environment.
- `model` & `model_fallbacks`: Primary model and fallback list retried on transient failures (`429`, `5xx`).
- `max_input_chars`: Maximum characters captured before aborting (default `8000`).
- `timeout_seconds`: HTTP request timeout (default `60`).
- `led_key` / `win_led_key`: Keyboard LED indicator (`"numlock"`, `"capslock"`, or `"scrolllock"`).
- `set_key_hotkey`: Shortcut to open the API key dialog (default `"ctrl+alt+k"`, or `"none"` to disable).
- `popup`: Controls `enabled`, `auto_show`, `toggle_hotkey`, `width`, `max_height`, `font_size`, and `error_seconds`.
- `hotkeys`: Map of shortcut strings to `{ "name": "...", "system_prompt": "..." }`.

## Troubleshooting

- **Windows SmartScreen or antivirus warning**: Unsigned Go binaries that call `RegisterHotKey`, `SendInput`, and write a `Run` registry key can trigger heuristic warnings. Building locally from source with `build.bat` avoids downloading prebuilt executables.
- **Hotkey fails to register (`error 1409`)**: Another application already owns that global shortcut. Change the shortcut in `config.json` and restart GhostClip.
- **Diagnostics**: Check `ghostclip.log` next to `GhostClip.exe` (remember to restart GhostClip after editing `config.json`, except for `api_key` updates which reload automatically).
- **Popup**: If fails to work, try changing | "popup": {"enabled": true, | to false in the config.json file.

## License

[MIT](LICENSE)
