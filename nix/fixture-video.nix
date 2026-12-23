# Generated test pattern that passes for a film and an episode. Radarr takes a film under
# 10 minutes for a sample, and Sonarr wants 100 MiB for a 25-minute episode in 1080p, which
# a constant bitrate reaches with filler.
{ runCommand, ffmpeg-headless }:
runCommand "projpira-fixture-video.mkv" { nativeBuildInputs = [ ffmpeg-headless ]; } ''
  ffmpeg -nostdin -loglevel error \
    -f lavfi -i testsrc2=size=1920x1080:rate=10 -f lavfi -i sine=frequency=440 -t 620 \
    -c:v libx264 -preset ultrafast -pix_fmt yuv420p -g 50 \
    -b:v 1400k -minrate 1400k -maxrate 1400k -bufsize 1400k -x264-params nal-hrd=cbr \
    -c:a aac -b:a 64k -ac 2 -metadata:s:a:0 language=eng \
    -fflags +bitexact -flags +bitexact -f matroska $out
  size=$(stat -c %s $out)
  ((size > 100 * 1024 * 1024 && size < 125 * 1024 * 1024)) || {
    echo "unexpected size: $size" >&2
    exit 1
  }
''
