# How an agent writes a tour

A tour shows the reader a piece of existing code: your words above live excerpts, in one tab.
1. Write a plain text file outside the worktree and run `kgz tour FILE` (or `-` for stdin).
2. The first line is `# Title`.
3. The next paragraph is the answer, in at most 40 words.
4. A stop is a line holding only `path/file.go:FIRST-LAST` (path relative to the worktree, at most 60 lines).
5. The lines just above a stop, with no blank line between, are its sentence: why to look there.
6. At most 12 stops. Anything bad refuses the whole tour, and every reason is printed.
The tour lives until its tab closes; nothing is saved. When the code under a stop changes after you hand it over, its sentence shows "code changed since this was written". The item keys do not step stops yet.
