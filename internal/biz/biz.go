package biz

// 根包只保留跨领域共享类型（如 ListOption / ListOptions）。
// 各领域的 ProviderSet 由 internal/biz/<domain> 分别提供，在 cmd/server/wire.go 中聚合。
