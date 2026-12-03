#!/bin/sh
# Generates the synthetic media inside a Jellyfin container. Runs there.
set -eu

ffmpeg=/usr/lib/jellyfin-ffmpeg/ffmpeg
if [ ! -x "$ffmpeg" ]; then
  echo "no ffmpeg at $ffmpeg in this image" >&2
  exit 1
fi

# video <file> <size> <seconds>
video() {
  "$ffmpeg" -v error -y -f lavfi -i "testsrc2=size=$2:rate=15:duration=$3" -f lavfi -i "sine=duration=$3" \
    -c:v libx264 -preset ultrafast -c:a aac -shortest "$1"
}

movie="/media/movies/Synthetic Movie (2020)"
# Large enough that transcoding it is still running when the test looks.
feature="/media/movies/Synthetic Feature (2021)"
season="/media/shows/Synthetic Show/Season 01"
album="/media/music/Synthetic Artist/Synthetic Album"
mkdir -p "$movie" "$feature" "$season" "$album"

video "$movie/Synthetic Movie (2020).mkv" 320x240 400
"$ffmpeg" -v error -y -f lavfi -i "testsrc2=size=200x300" -frames:v 1 "$movie/poster.jpg"
video "$feature/Synthetic Feature (2021).mkv" 1280x720 900
cp "$movie/Synthetic Movie (2020).mkv" "$season/Synthetic Show S01E01.mkv"
"$ffmpeg" -v error -y -f lavfi -i "sine=duration=60" -c:a flac "$album/01 Synthetic Track.flac"
