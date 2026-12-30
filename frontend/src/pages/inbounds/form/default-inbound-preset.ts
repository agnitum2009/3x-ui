import { RandomUtil } from '@/utils';
import { RealityStreamSettingsSchema, type RealityStreamSettings } from '@/schemas/protocols/security/reality';

// Default inbound preset for VLESS + REALITY + TCP (Vision) deployments.
// Static policy parameters mirror the reference S20P baseline; secret-bearing
// or identity fields (privateKey/publicKey keypair, shortIds, spiderX, client UUIDs)
// are generated dynamically per inbound and never hardcoded here.
export const DEFAULT_INBOUND_PORT = 18443;
export const DEFAULT_REALITY_TARGET = 'www.apple.com:443';
export const DEFAULT_REALITY_SERVER_NAMES: readonly string[] = ['www.apple.com'];
export const DEFAULT_REALITY_MIN_CLIENT_VER = '0.0.0';

export function randomRealityShortIds(): string[] {
  return RandomUtil.randomShortIds()
    .split(',')
    .map((s) => s.trim())
    .filter(Boolean);
}

export function buildDefaultRealitySettings(): RealityStreamSettings {
  return RealityStreamSettingsSchema.parse({
    target: DEFAULT_REALITY_TARGET,
    serverNames: [...DEFAULT_REALITY_SERVER_NAMES],
    minClientVer: DEFAULT_REALITY_MIN_CLIENT_VER,
    maxClientVer: '',
    maxTimediff: 0,
    shortIds: randomRealityShortIds(),
    settings: {
      fingerprint: 'chrome',
      spiderX: `/${RandomUtil.randomSeq(15)}`,
    },
  });
}
