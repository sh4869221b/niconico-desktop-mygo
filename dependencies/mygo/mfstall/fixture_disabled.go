//go:build mygo_mf_stall_observer && !mygo_mf_stall_fixture

package mfstall

type fixtureFlag struct{}

func (*Writer) FixtureHold() {}
