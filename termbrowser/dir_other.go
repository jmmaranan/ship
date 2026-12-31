//go:build !unix

package termbrowser

func verifyPrivateDir(_ string, _ bool) error { return nil }
