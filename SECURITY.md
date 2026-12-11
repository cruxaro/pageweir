# Security

Pageweir processes local files and performs no network requests. Its display escapes bytes that could be interpreted as terminal control sequences. Input size, commands, copied text, in-process history and save records have explicit bounds. The editor uses a private unlinked spool and creates a complete checked replacement before installing it. It uses exclusive publication for recovered copies.

Keep the working directory under your control. The save protocol checks the target identity and ordinary metadata but cannot coordinate an unrelated writer between the final check and rename. Local filesystems with same-directory atomic rename, hard links and reliable directory sync support the full recovery protocol. The SHA-256 receipt detects corruption. It is not an authentication mechanism against someone who can change both a stage and its receipt.

Use [GitHub private vulnerability reporting](https://github.com/orivstelq/pageweir/security) if enabled, or file an issue describing the affected functionality without including confidential paths or file contents.
