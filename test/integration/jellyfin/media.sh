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
short="/media/movies/Synthetic Short (2022)"
book="/media/books/Synthetic Author/Synthetic Audiobook"
mkdir -p "$movie" "$feature" "$season" "$album" "$short" "$book"

video "$movie/Synthetic Movie (2020).mkv" 320x240 400
"$ffmpeg" -v error -y -f lavfi -i "testsrc2=size=200x300" -frames:v 1 "$movie/poster.jpg"
video "$feature/Synthetic Feature (2021).mkv" 1280x720 900
cp "$movie/Synthetic Movie (2020).mkv" "$season/Synthetic Show S01E01.mkv"
"$ffmpeg" -v error -y -f lavfi -i "sine=duration=60" -c:a flac "$album/01 Synthetic Track.flac"
# A local trailer, found by its file name.
cp "$movie/Synthetic Movie (2020).mkv" "$movie/Synthetic Movie (2020)-trailer.mkv"
# A local extra that is not a trailer, found by its folder.
mkdir -p "$movie/behind the scenes"
cp "$movie/Synthetic Movie (2020).mkv" "$movie/behind the scenes/Synthetic Making Of.mkv"
# Shorter than the server's MinResumeDurationSeconds (300).
video "$short/Synthetic Short (2022).mkv" 320x240 200
# Longer than twice the audiobook resume margins (5 minutes each).
"$ffmpeg" -v error -y -f lavfi -i "sine=duration=1200" -c:a aac -b:a 32k "$book/Synthetic Audiobook.m4b"
