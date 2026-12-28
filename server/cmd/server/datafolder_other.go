//go:build !unix

package main

// explainUnwritable: files have no owner's id here.
func explainUnwritable(_ string, err error) error { return err }
