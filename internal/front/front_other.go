//go:build !darwin

package front

func App() (pid int, name string) { return 0, "" }
