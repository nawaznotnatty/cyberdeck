---
name: golang-patterns
description: Idiomatic Go architecture, context propagation, clean interfaces, and safe concurrency patterns. Use when writing or refactoring Go packages in cmd/ and internal/.
---
# Idiomatic Go Patterns
1. Keep domain packages pure (no OS/network imports) and invert dependencies via small interfaces in internal/providers/.
2. Propagate context.Context as the first argument on every blocking, I/O, or lifecycle function; ensure every goroutine has an explicit cancellation path and bounded shutdown.
3. Wrap errors with fmt.Errorf("%w") and check sentinel errors with errors.Is / errors.As. Never ignore returned errors on Close, Flush, Sync, or Rename during durable writes.
4. Protect shared state with explicit sync.Mutex/RWMutex ownership or single-owner actor loops; avoid hidden global mutable state.
