package music

// Sentinels shared by the AppleScript and the parser.
const (
	FieldSep   = "\u001f"
	NotRunning = "NOT_RUNNING"
	Stopped    = "STOPPED"
	// Unavailable means the player is not stopped, but current track could
	// not be read. That is not the same as STOPPED: clearing presence on it
	// hides a song that is still playing.
	Unavailable  = "UNAVAILABLE"
	MissingValue = "missing value"
)

// NowPlayingScript asks Music.app for the current track and returns either a
// sentinel or nine fields joined by the ASCII unit separator:
// state, persistent ID, title, artist, album, duration, position,
// album artist, media kind.
const NowPlayingScript = `on clean(t)
	if t is missing value then return ""
	set s to t as text
	set AppleScript's text item delimiters to {(ASCII character 31), return, linefeed, tab}
	set parts to text items of s
	set AppleScript's text item delimiters to " "
	set r to parts as text
	set AppleScript's text item delimiters to ""
	return r
end clean

tell application "Music"
	if it is not running then return "NOT_RUNNING"
	set ps to player state as text
	if ps is "stopped" then return "STOPPED"
	try
		set t to current track
	on error
		return "UNAVAILABLE"
	end try
	set pid to ""
	try
		set pid to persistent ID of t
	end try
	if pid is missing value then set pid to ""
	set dur to 0
	try
		set dur to duration of t
	end try
	if dur is missing value then set dur to 0
	set pos to 0
	try
		set pos to player position
	end try
	if pos is missing value then set pos to 0
	-- Emitted as integers: 1-second granularity is well inside the seek
	-- tolerance, and it avoids ` + "`real as text`" + ` honouring a locale's comma
	-- decimal separator, which would make every duration unparseable.
	set albArtist to ""
	try
		set albArtist to my clean(album artist of t)
	end try
	set kind to ""
	try
		set kind to (media kind of t) as text
	end try
	set out to {ps, pid, my clean(name of t), my clean(artist of t), my clean(album of t), (round dur) as text, (round pos) as text, albArtist, kind}
	set AppleScript's text item delimiters to (ASCII character 31)
	set r to out as text
	set AppleScript's text item delimiters to ""
	return r
end tell
`
