// Plays for component tests. `recorded` is what the API answers for sessions
// recorded from real servers (written by internal/web's fixture test).
import fixture from './fixtures/activity.json';
import type { Activity } from './server';

export const recorded = fixture.items as unknown as Activity[];

export const bare: Activity = {
  id: 'bare',
  serverId: 1,
  userId: 'u1',
  itemId: 'a0000000000000000000000000000001',
  state: 'playing',
  startedAt: '2026-01-01T10:00:00Z',
  positionSeconds: 0,
  stream: {},
};

export const full: Activity = {
  ...bare,
  id: 'full',
  userName: 'Ada',
  userArchived: true,
  title: 'Pilot',
  snapshot: { type: 'Episode', seriesName: 'A series', index: 0, parentIndex: 2, productionYear: 2024 },
  client: 'Jellyfin Web',
  clientVersion: '10.11.0',
  deviceName: 'Firefox',
  network: 'wan',
  address: '203.0.113.9',
  positionSeconds: 90,
  runtimeSeconds: 3600,
  stream: {
    playMethod: 'Transcode',
    container: 'mkv',
    deliveredContainer: 'ts',
    transcodeReasons: ['VideoCodecNotSupported'],
    serverHardwareSetting: 'vaapi',
    bitsPerSecond: 4_000_000,
    bitrateSource: 'transcode',
    bitrateIsEstimate: true,
    transcodeSpeed: 1.5,
    transcodeProgress: 42,
    video: {
      decision: 'transcode',
      source: { codec: 'hevc', width: 3840, height: 2160, videoRangeType: 'HDR10' },
      delivered: { codec: 'h264', width: 1280, height: 720 },
    },
    audio: {
      decision: 'copy',
      source: { codec: 'eac3', language: 'eng', channelLayout: '5.1', spatialFormat: 'DolbyAtmos' },
      delivered: { codec: 'eac3', channels: 6 },
    },
    subtitle: { decision: 'burn_in', derived: true, source: { codec: 'pgssub', language: 'fre' } },
  },
};

export const channel: Activity = {
  ...bare,
  id: 'channel',
  title: 'News',
  snapshot: { type: 'TvChannel' },
  liveChannel: {
    channel: 'News',
    number: '7',
    program: { title: 'Evening', start: '2026-01-01T10:00:00Z', end: '2026-01-01T11:00:00Z' },
  },
  stream: { playMethod: 'DirectPlay' },
};
