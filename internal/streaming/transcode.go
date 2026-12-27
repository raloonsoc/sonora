package streaming

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// TranscodeFormat is the complete encoding policy for one target format:
// the ffmpeg encoder settings, the cache file extension, and the MIME type
// reported to the client. Everything that affects the produced bytes lives
// here so the cache key can be derived from it.
type TranscodeFormat struct {
	Codec         string
	CodecArgs     []string
	Bitrate       string
	SampleRate    int
	Container     string // -f is explicit because ffmpeg writes to "<dest>.tmp" and can't infer the container from the extension.
	ContainerArgs []string
	Extension     string
	ContentType   string
}

// Opus is the default: at equal bitrate it's the most transparent of the
// three to the ear, so a client that doesn't ask for a specific format
// (via the OpenSubsonic "format" query param) gets the best fidelity
// Sonora can offer without falling back to lossless.
var formatOpus = TranscodeFormat{
	Codec:       "libopus",
	Bitrate:     "128k",
	SampleRate:  48000,
	Container:   "ogg",
	Extension:   "opus",
	ContentType: "audio/opus",
}

// AAC needs a fragmented MP4 container, not raw ADTS. Plain "-c:a aac"
// streams ADTS, which Safari, macOS/iOS apps, and Amperfy fail to play at
// all (navidrome/navidrome#2194). 192k because AAC needs a higher bitrate
// than Opus to reach comparable transparency.
var formatAAC = TranscodeFormat{
	Codec:         "aac",
	Bitrate:       "192k",
	SampleRate:    48000,
	Container:     "ipod",
	ContainerArgs: []string{"-movflags", "frag_keyframe+empty_moov"},
	Extension:     "m4a",
	ContentType:   "audio/mp4",
}

// MP3 is the lowest-fidelity of the three at a comparable bitrate, but is
// the closest thing to a universally-supported fallback across Subsonic
// clients — offered only when a client explicitly asks for it.
var formatMP3 = TranscodeFormat{
	Codec:       "libmp3lame",
	Bitrate:     "192k",
	SampleRate:  48000,
	Container:   "mp3",
	Extension:   "mp3",
	ContentType: "audio/mpeg",
}

var transcodeFormats = map[string]TranscodeFormat{
	"opus": formatOpus,
	"aac":  formatAAC,
	"mp3":  formatMP3,
}

// minTranscodeBitrateKbps prevents absurdly low client caps from producing
// unplayable audio or re-encoding low-bitrate sources upwards.
const minTranscodeBitrateKbps = 32

// mp3CBRBitrates lists MPEG-1 Layer III CBR rates up to formatMP3's default.
// LAME rounds unsupported rates to the nearest entry, which can exceed the cap.
var mp3CBRBitrates = []int{32, 40, 48, 56, 64, 80, 96, 112, 128, 160, 192}

func parseBitrateKbps(bitrate string) int {
	n, err := strconv.Atoi(strings.TrimSuffix(strings.TrimSpace(bitrate), "k"))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func roundDownMP3Bitrate(kbps int) int {
	chosen := minTranscodeBitrateKbps
	for _, rate := range mp3CBRBitrates {
		if rate <= kbps {
			chosen = rate
		} else {
			break
		}
	}
	return chosen
}

func effectiveBitrateKbps(format TranscodeFormat, maxBitRate int) int {
	def := parseBitrateKbps(format.Bitrate)
	if maxBitRate <= 0 {
		return def
	}
	capKbps := min(def, maxBitRate)
	if capKbps < minTranscodeBitrateKbps {
		capKbps = minTranscodeBitrateKbps
	}
	if format.Codec == "libmp3lame" {
		capKbps = roundDownMP3Bitrate(capKbps)
	}
	return capKbps
}

func surroundBitrateKbps(channels, quad, ch51, ch71 int) int {
	switch {
	case channels <= 4:
		return quad
	case channels <= 6:
		return ch51
	default:
		return ch71
	}
}

// surroundLayoutFilter forces a fixed target layout per channel count.
// libopus mapping_family 1 rejects side layouts (such as 5.1(side) from
// AC-3/E-AC-3) and >8 channels, and native aac rejects >8 channels. Letting
// aformat pick the "nearest" layout from a list is not stable across ffmpeg
// releases (6.1 turned 5.0(side) into 6.1 and 10 channels into 5.0), so the
// target depends only on the channel count.
func surroundLayoutFilter(channels int) string {
	layout := "7.1"
	switch channels {
	case 3:
		layout = "3.0"
	case 4:
		layout = "quad"
	case 5:
		layout = "5.0"
	case 6:
		layout = "5.1"
	case 7:
		layout = "6.1"
	}
	return "aformat=channel_layouts=" + layout
}

// withChannels adapts the format for a source with the given channel count.
// Mono, stereo and unknown (<= 2) counts leave the format unchanged so
// existing cache keys remain valid.
func (f TranscodeFormat) withChannels(channels int) TranscodeFormat {
	if channels <= 2 {
		return f
	}
	switch f.Codec {
	case "libopus":
		// Surround needs more headroom than stereo (~43-48 kbps/ch with
		// coupled streams and a narrow LFE band); mapping_family 1 keeps
		// standard surround channel layouts intact in Ogg Opus.
		f.Bitrate = strconv.Itoa(surroundBitrateKbps(channels, 192, 256, 384)) + "k"
		f.CodecArgs = append(slices.Clone(f.CodecArgs), "-mapping_family", "1", "-af", surroundLayoutFilter(channels))
	case "aac":
		// AAC needs ~64 kbps/ch for surround transparency. Native aac handles
		// standard layouts up to 8 channels directly; only >8-channel layouts
		// (e.g. 5.1.4, 9.1.6) fail without remapping.
		f.Bitrate = strconv.Itoa(surroundBitrateKbps(channels, 256, 384, 512)) + "k"
		if channels > 8 {
			f.CodecArgs = append(slices.Clone(f.CodecArgs), "-af", surroundLayoutFilter(channels))
		}
	case "libmp3lame":
		// MP3 is limited to 2 channels; downmix explicitly rather than
		// relying on ffmpeg's silent default.
		f.CodecArgs = append(slices.Clone(f.CodecArgs), "-ac", "2")
	}
	return f
}

// withMaxBitRate returns the format limited to maxBitRate kbps (0 = no limit).
func (f TranscodeFormat) withMaxBitRate(maxBitRate int) TranscodeFormat {
	if maxBitRate <= 0 {
		return f
	}
	f.Bitrate = strconv.Itoa(effectiveBitrateKbps(f, maxBitRate)) + "k"
	if f.Codec == "libopus" {
		if slices.Contains(f.CodecArgs, "-mapping_family") {
			// Constrained VBR still overshoots tight caps on surround sources
			// (e.g. 41 kbps at 32k), so capped surround uses hard CBR.
			f.CodecArgs = append(slices.Clone(f.CodecArgs), "-vbr", "off")
		} else {
			// libopus' default VBR overshoots the target by 25% or more on tonal
			// material, so even the 128k default can break a 160k client limit.
			f.CodecArgs = append(slices.Clone(f.CodecArgs), "-vbr", "constrained")
		}
	}
	return f
}

// ResolveFormat maps an OpenSubsonic "format" query param to a supported
// TranscodeFormat, defaulting to Opus when requested is empty or not one
// Sonora knows how to produce.
func ResolveFormat(requested string) TranscodeFormat {
	if f, ok := transcodeFormats[strings.ToLower(strings.TrimSpace(requested))]; ok {
		return f
	}
	return formatOpus
}

func (f TranscodeFormat) profile() string {
	parts := []string{
		f.Codec,
		f.Bitrate,
		strconv.Itoa(f.SampleRate),
		f.Container,
		strings.Join(f.ContainerArgs, " "),
	}
	// Appended only when set, so existing cache entries keep their key.
	if len(f.CodecArgs) > 0 {
		parts = append(parts, strings.Join(f.CodecArgs, " "))
	}
	return strings.Join(parts, "|")
}

// cacheKey is a short digest of the encoding profile. Cache files are keyed
// by it so changing any encoder setting invalidates previously produced
// output instead of serving stale audio.
func (f TranscodeFormat) cacheKey() string {
	sum := sha256.Sum256([]byte(f.profile()))
	return hex.EncodeToString(sum[:4])
}

func (f TranscodeFormat) ffmpegArgs() []string {
	args := []string{
		"-vn",
		"-c:a", f.Codec,
		"-b:a", f.Bitrate,
		"-ar", strconv.Itoa(f.SampleRate),
		"-f", f.Container,
	}
	args = append(args, f.CodecArgs...)
	return append(args, f.ContainerArgs...)
}

// Transcode converts sourcePath to the given format at destPath. The
// output is written to a temp file and renamed into place only on
// success, so a cancelled or failed ffmpeg run never leaves a partial file
// where CacheExists would mistake it for a valid cache entry.
func Transcode(ctx context.Context, sourcePath, destPath string, format TranscodeFormat) error {
	tmpPath := destPath + ".tmp"
	// -map 0:a:0 keeps ingest and transcoding on the same first audio stream
	// in multi-track containers without changing profile()/cache keys.
	args := append([]string{"-y", "-i", sourcePath, "-map", "0:a:0"}, format.ffmpegArgs()...)
	args = append(args, tmpPath)

	cmd := exec.CommandContext(ctx, "ffmpeg", args...)
	if err := cmd.Run(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("streaming: transcoding to %s: %w", format.Extension, err)
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		return fmt.Errorf("streaming: moving transcoded file into place: %w", err)
	}
	return nil
}
