// Package mkv is a pure-Go Matroska backend: it probes tracks and rewrites a
// file with tracks removed, reordered or re-flagged, without re-encoding.
package mkv

// Element IDs used here (Matroska spec, RFC 9559).
const (
	idEBML        = 0x1A45DFA3
	idSegment     = 0x18538067
	idSeekHead    = 0x114D9B74
	idSeek        = 0x4DBB
	idSeekID      = 0x53AB
	idSeekPos     = 0x53AC
	idInfo        = 0x1549A966
	idTimestampSc = 0x2AD7B1
	idDuration    = 0x4489
	idTracks      = 0x1654AE6B
	idTrackEntry  = 0xAE
	idTrackNumber = 0xD7
	idTrackUID    = 0x73C5
	idTrackType   = 0x83
	idFlagEnabled = 0xB9
	idFlagDefault = 0x88
	idFlagForced  = 0x55AA
	idFlagHI      = 0x55AB
	idFlagVI      = 0x55AC
	idFlagOrig    = 0x55AE
	idFlagComment = 0x55AF
	idName        = 0x536E
	idLanguage    = 0x22B59C
	idLangBCP47   = 0x22B59D
	idCodecID     = 0x86
	idAudio       = 0xE1
	idChannels    = 0x9F
	idCluster     = 0x1F43B675
	idTimestamp   = 0xE7
	idSilent      = 0x5854
	idPosition    = 0xA7
	idPrevSize    = 0xAB
	idSimpleBlock = 0xA3
	idBlockGroup  = 0xA0
	idBlock       = 0xA1
	idRefBlock    = 0xFB
	idEncBlock    = 0xAF
	idCues        = 0x1C53BB6B
	idCuePoint    = 0xBB
	idCueTime     = 0xB3
	idCueTrackPos = 0xB7
	idCueTrack    = 0xF7
	idCueClusPos  = 0xF1
	idChapters    = 0x1043A770
	idEdition     = 0x45B9
	idChapAtom    = 0xB6
	idChapUID     = 0x73C4
	idChapStart   = 0x91
	idChapEnd     = 0x92
	idChapDisplay = 0x80
	idChapString  = 0x85
	idChapLang    = 0x437C
	idTags        = 0x1254C367
	idTag         = 0x7373
	idTargets     = 0x63C0
	idTagTrackUID = 0x63C5
	idAttachments = 0x1941A469
	idVoid        = 0xEC
	idCRC32       = 0xBF
)

func isTopLevel(id uint32) bool {
	switch id {
	case idSeekHead, idInfo, idTracks, idChapters, idCluster, idCues, idAttachments, idTags:
		return true
	}
	return false
}
