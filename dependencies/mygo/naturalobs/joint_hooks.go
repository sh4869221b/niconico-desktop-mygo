package naturalobs

import (
	"errors"
	"os"
)

func configureJoint(s *session) error {
	if os.Getenv("MYGO_JOINT_SERIES") != "1" {
		return nil
	}
	if s.acquisition == nil || !usesNativeQPC(s.acquisition.Report.Bridge.Mode) {
		return errors.New("joint series requires existing acq3 boundary/qpc mode")
	}
	s.joint = newJoint(0)
	if s.acquisition.Report.Bridge.Mode == "qpc-native" {
		s.joint.Schema = nativeJointSchema
		s.joint.ClockScope = "direct UI-pump QPC and native boundaries; no Go-clock conversion"
	}
	return nil
}
func jointAcquisition(s *session, e AcquisitionEvent) {
	j := s.joint
	if j == nil {
		return
	}
	if !s.active || !captureRange(s.media) {
		return
	}
	if e.Host != s.host || e.Source != s.source {
		if j.Schema == nativeJointSchema && (e.Host == s.host || e.Source == s.source) {
			j.ContextChanges++
		}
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
	if j.Schema == nativeJointSchema {
		c := currentJointContext(s)
		if !j.acceptContext(c) {
			return
		}
		if e.ArmGeneration != c.arm || e.Generation != c.generation || e.Surface == 0 || !e.MatchedSurface {
			j.WriterMismatch++
			return
		}
	}
	j.acquisition(e)
}
func currentJointContext(s *session) jointContext {
	return jointContext{s.epoch, s.host, s.source, s.diagnostic.ArmGeneration, s.diagnostic.Natural.Generation}
}

func jointNote(s *session, stream uint8, value int64) {
	if s.joint != nil && s.active && captureRange(s.media) && s.currentHost == s.host {
		j := s.joint
		if j.Schema != nativeJointSchema {
			j.note(stream, value)
			return
		}
		// Both callers run on the bound UI pump. No polling or Go-clock fit.
		if !j.acceptContext(currentJointContext(s)) {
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
		q, ok := bridgeQPCRead()
		j.directNote(stream, value, q, ok)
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
	if s.joint.Schema == nativeJointSchema {
		j := s.joint
		if j.origin < b.Begin.QPC || j.last > b.End.QPC || j.origin <= 0 {
			j.InvalidFences++
		}
		j.OriginFromBridge = j.origin - b.Begin.QPC
	}
	r := s.joint.finish()
	return &r
}
