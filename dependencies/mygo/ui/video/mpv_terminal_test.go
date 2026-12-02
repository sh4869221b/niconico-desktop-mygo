package video

import "testing"

func TestMPVCacheKeepsFirstReaderEOFAndPerTrackExtent(t *testing.T) {
	var timeline MPVCacheTimeline
	timeline.record(&MPVCacheSample{ObservedNS: 1, Video: &MPVCacheTrack{EndMS: new(int64(6000))}})
	timeline.record(&MPVCacheSample{ObservedNS: 2, ReaderEOF: true, ForwardBytes: new(int64(900)),
		Audio: &MPVCacheTrack{EndMS: new(int64(12000))}, Video: &MPVCacheTrack{EndMS: new(int64(6200))}})
	timeline.record(&MPVCacheSample{ObservedNS: 3, ReaderEOF: true, ForwardBytes: new(int64(0))})
	if timeline.Samples != 3 || timeline.FirstReaderEOF.ObservedNS != 2 || *timeline.FirstReaderEOF.ForwardBytes != 900 ||
		*timeline.MaxAudioEndMS != 12000 || *timeline.MaxVideoEndMS != 6200 || timeline.Latest.ObservedNS != 3 ||
		timeline.Latest.Audio != nil || timeline.Latest.Video != nil {
		t.Fatalf("reader EOF and queue drain were conflated: %+v", timeline)
	}
}
