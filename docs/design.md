# Pageweir design

Pageweir is a terminal editor for large UTF-8 files. Open a regular file, navigate by byte offset or a text search, view a bounded window, and edit with undo and redo. The editor preserves the original bytes and permits a safe, explicit recovery when a save reaches its prepared stage.

The piece table references an open original file and an append-only private edit file. Keeping slices on disk avoids a whole-file allocation. Prefix lengths provide logarithmic lookup for small reads and cursor moves. Edits rebuild the capped piece index. An inverse operation records affected pieces for undo. A vector is simpler at these limits than a balanced piece tree or rope. Buffered positioned reads give the application a visible I/O bound and avoid the lifetime and truncation issues of memory-mapped source files. A streaming prefix matcher can find text that crosses piece or read-buffer boundaries.

A save streams a complete replacement to a sibling file, syncs it, and publishes a checked recovery record. Before the final rename, check the original file identity and metadata. Sync the directory after the atomic same-directory replacement. A later invocation verifies a fully staged replacement's bytes before resuming, and offers an exclusive copy when the target has changed. A power or storage failure depends on filesystem sync semantics. The editor measures real wall latency, Go heap allocation, and the process's maximum resident set size separately.

Verification compares piece-table operations with a whole-string oracle on small generated cases, rehearses interruption and external target modification, and edits near the end of a fixture larger than the configured buffer.

- [Visual Studio Code text-buffer design](https://code.visualstudio.com/blogs/2018/03/23/text-buffer-reimplementation)
- [Go File.ReadAt](https://pkg.go.dev/os#File.ReadAt)
- [POSIX rename](https://pubs.opengroup.org/onlinepubs/9799919799/functions/rename.html)

## Alternatives and display

An immutable balanced rope shares tree nodes across edits and has better asymptotic behavior for heavily fragmented documents. Pageweir uses a short indexed vector because its piece limits keep edit rebuilds bounded and make inverse records easy to audit. The cumulative byte index provides binary search to find the containing piece. It deliberately avoids a full line index, which would need a scan at open and bookkeeping for each edit.

Memory mapping can reduce explicit reads, but work on concurrently truncated files can fault and mapping size is distinct from resident memory. Positioned I/O returns read errors to the editor and isolates its streaming buffer size. A full-screen editor can retain visible rows and redraw changed regions on demand. Pageweir renders a bounded cursor-relative viewport whenever the user asks for it and keeps the rest of the document out of the display path.

- [Boehm, Atkinson and Plass on ropes](https://www.cs.tufts.edu/comp/150FP/archive/hans-boehm/ropes.pdf)
- [POSIX memory mapping](https://pubs.opengroup.org/onlinepubs/9799919799/functions/mmap.html)
- [GNU Emacs redisplay](https://www.gnu.org/software/emacs/manual/html_node/elisp/Redisplay.html)
