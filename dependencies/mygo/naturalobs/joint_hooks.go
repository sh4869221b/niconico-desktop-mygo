package naturalobs

import (
	"errors"
	"os"
)

func configureJoint(s *session) error {
	if os.Getenv("MYGO_JOINT_SERIES") != "1" {
		return nil
	}
	if s.acquisition == nil || s.acquisition.Report.Bridge.Mode != "qpc" {
		return errors.New("joint series requires existing acq3 boundary/qpc mode")
	}
	s.joint = newJoint(0)
	return nil
}
func jointAcquisition(s *session, e AcquisitionEvent) {
	j := s.joint
	if j == nil {
		return
	}
	if !s.active || !captureRange(s.media) || e.Host != s.host || e.Source != s.source {
		return
	}
	if j.Hz == 0 {
		j.Hz = s.acquisition.Report.Bridge.Frequency
		j.epoch = s.epoch
	}
	if j.Hz <= 0 {
		j.InvalidFences++
		return
	}
	if j.epoch != s.epoch {
		j.ContextChanges++
		return
	}
	j.acquisition(e)
}
func jointNote(s *session, stream uint8, value int64) {
	if s.joint != nil && s.active && captureRange(s.media) && s.currentHost == s.host {
		s.joint.note(stream, value)
	}
}
func jointFinish(s *session) *JointReport {
	if s.joint == nil {
		return nil
	}
	b := s.acquisition.Report.Bridge
	if !b.Bound || b.Invalid != 0 || b.Failures != 0 || b.Frequency <= 0 || b.Frequency != b.EndFrequency || b.Frequency != s.joint.Hz {
		s.joint.InvalidFences++
	}
	r := s.joint.finish()
	return &r
}
