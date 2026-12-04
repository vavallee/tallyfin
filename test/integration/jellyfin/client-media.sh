#!/bin/sh
# The media the web client is driven with, made inside a Jellyfin container: one
# video a browser plays as it is, with two audio and two subtitle tracks.
set -eu

ffmpeg=/usr/lib/jellyfin-ffmpeg/ffmpeg
dir="/media/clients/Synthetic Tracks (2023)"
mkdir -p "$dir" /media/tv
"$ffmpeg" -v error -y -f lavfi -i testsrc2=size=320x240:rate=15:duration=300 \
  -f lavfi -i sine=frequency=440:duration=300 -f lavfi -i sine=frequency=880:duration=300 \
  -map 0 -map 1 -map 2 -c:v libvpx-vp9 -deadline realtime -cpu-used 8 -b:v 100k -c:a libopus -b:a 32k \
  -metadata:s:a:0 language=eng -metadata:s:a:1 language=ger "$dir/Synthetic Tracks (2023).webm"
for language in eng ger; do
  printf '1\n00:00:00,000 --> 00:05:00,000\nsynthetic %s\n' "$language" >"$dir/Synthetic Tracks (2023).$language.srt"
done
