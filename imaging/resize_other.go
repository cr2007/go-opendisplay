//go:build !amd64 || purego

package imaging

// fastPass gives nil: there is no fast code for this processor.
func fastPass(_ picture, _, _ int, _, _ filter) rowMaker { return nil }
