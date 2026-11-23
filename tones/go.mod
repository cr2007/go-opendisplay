module github.com/cr2007/go-opendisplay/tones

go 1.27.4

require (
	github.com/cr2007/go-opendisplay v0.0.0-00010101000000-000000000000
	github.com/jfreymuth/oggvorbis v1.0.6
	github.com/mewkiz/flac v1.0.14
	github.com/tphakala/go-mp3 v0.4.0
	gitlab.com/gomidi/midi/v2 v2.3.24
)

require (
	github.com/icza/bitio v1.1.0 // indirect
	github.com/mewkiz/pkg v0.0.0-20250417130911-3f050ff8c56d // indirect
	github.com/mewpkg/term v0.0.0-20241026122259-37a80af23985 // indirect
	github.com/tphakala/simd v1.16.0 // indirect
	golang.org/x/sys v0.50.0 // indirect
)

// The SDK root module has no release tag yet. Use the local copy.
replace github.com/cr2007/go-opendisplay => ../
