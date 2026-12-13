//go:build !linux

package report

type sampler struct{}

func (*sampler) sample(*Runtime) {}
