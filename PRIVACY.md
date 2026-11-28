# Privacy Notice

GhostClip is a local desktop utility with **no telemetry, analytics, or automatic update checks**. All network traffic goes strictly to the LLM API endpoint you configure in `config.json`.

## What Data Leaves Your Device

When you trigger a hotkey:

1. **Selected text (or clipboard fallback)**: GhostClip simulates `Ctrl+C` to read the active selection. If nothing is selected (the clipboard sequence number does not change), **it falls back to sending the text currently stored on your clipboard**, up to `max_input_chars` (default `8000` characters).
2. **System prompt & model configuration**: The matching `system_prompt` and `model` name from `config.json` are included in the `/chat/completions` request.
3. **API key**: Sent in the `Authorization: Bearer ...` HTTPS header to your configured `base_url`.

> **Caution**: Avoid triggering a GhostClip hotkey when no text is selected if your clipboard recently held a password, API token, 2FA code, or sensitive personal data.

## Transport Security

- GhostClip requires `https://` for remote `base_url` endpoints and enforces TLS 1.2 or higher.
- Plaintext `http://` is permitted only for loopback hosts (`localhost`, `127.0.0.1`, `::1`) to support local LLM servers.

## Local Storage & Clipboard Side Effects

- **Configuration (`config.json`)**: If you save your API key through `--set-key` or the `Ctrl+Alt+K` dialog, it is stored in plaintext inside `config.json` next to `GhostClip.exe`. On Windows, Go's file mode bits do not apply strict per-user NTFS ACLs; install GhostClip inside your own user profile directory (never a shared folder), or prefer setting the `GHOSTCLIP_API_KEY` environment variable instead of storing the key on disk.
- **Logs (`ghostclip.log`)**: Records timestamps, hotkey names, character counts, model names, latency, and up to 300 characters of HTTP error responses. Clipboard input text and LLM responses are **not** logged. The log file appends without automatic rotation; delete it periodically if needed.
- **Clipboard**:
  - When a selection is captured, GhostClip restores previous plain text (`CF_UNICODETEXT`) if present, then replaces the clipboard with the LLM answer once received. Non-text clipboard items (images, files, custom formats) are not backed up and will be cleared when an answer is written.
  - LLM answers written to the clipboard may be retained by Windows Clipboard History (`Win+V`) or third-party clipboard managers.
