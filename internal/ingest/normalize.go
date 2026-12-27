package ingest

import (
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/raloonsoc/sonora/internal/domain"
)

// ErrVideoFile reports a container holding a real (non-attached_pic) video stream.
var ErrVideoFile = errors.New("video stream present")

// VideoFileError wraps ErrVideoFile with the file identity observed before
// probing so callers do not cache a replacement file written mid-ingest.
type VideoFileError struct {
	Path    string
	ModTime int64
	Size    int64
}

func (e *VideoFileError) Error() string {
	return fmt.Sprintf("ingest: skipping %s: %s", e.Path, ErrVideoFile)
}

func (e *VideoFileError) Unwrap() error {
	return ErrVideoFile
}

func trackFromProbe(path string, output ffprobeOutput) (domain.Track, error) {
	durationFloat, err := strconv.ParseFloat(output.Format.Duration, 64)
	if err != nil {
		return domain.Track{}, fmt.Errorf("ingest: parsing duration: %w", err)
	}

	durationSeconds := int(durationFloat)

	var audioStream ffprobeStream
	found := false
	for _, s := range output.Streams {
		if s.CodecType == "video" && s.Disposition.AttachedPic == 0 {
			return domain.Track{}, fmt.Errorf("ingest: skipping %s: %w", path, ErrVideoFile)
		}
		if s.CodecType == "audio" && !found {
			audioStream = s
			found = true
		}
	}

	if !found {
		return domain.Track{}, fmt.Errorf("ingest: no audio stream found in %s", path)
	}

	title := output.Format.Tags["title"]
	genre := output.Format.Tags["genre"]
	trackNumberStr, _, _ := strings.Cut(output.Format.Tags["track"], "/")
	trackNumber, _ := strconv.Atoi(trackNumberStr)
	discNumberStr, _, _ := strings.Cut(output.Format.Tags["disc"], "/")
	discNumber, _ := strconv.Atoi(discNumberStr)
	bitRate, _ := strconv.Atoi(output.Format.BitRate)
	sizeBytes, _ := strconv.ParseInt(output.Format.Size, 10, 64)
	track := domain.Track{
		DurationSeconds: durationSeconds,
		Title:           title,
		Genre:           genre,
		Path:            path,
		TrackNumber:     trackNumber,
		DiscNumber:      discNumber,
		Format:          audioStream.CodecName,
		BitRate:         bitRate,
		SizeBytes:       sizeBytes,
	}
	return track, nil
}
