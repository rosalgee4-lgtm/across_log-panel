import { useEffect, useState } from 'react';

// Where an IP is registered and whose network it is, from the panel's offline IP database.
export interface IpInfo {
  kind: 'cn' | 'overseas' | 'reserved' | 'unknown';
  location: string;
  owner: string;
  cloud: boolean;
  asn: number;
  as_name: string;
}

const IPV4 = /^(25[0-5]|2[0-4]\d|1?\d?\d)(\.(25[0-5]|2[0-4]\d|1?\d?\d)){3}$/;

// A host column can hold a bare IP instead of a domain name.
export const isIpLiteral = (value: string): boolean => {
  const v = value.trim().replace(/^\[|\]$/g, '');
  return IPV4.test(v) || (v.includes(':') && /^[0-9a-fA-F:.]+$/.test(v));
};

const cache = new Map<string, IpInfo>();
const waiting = new Map<string, Set<(info: IpInfo) => void>>();
let queued = new Set<string>();
let timer: ReturnType<typeof setTimeout> | undefined;

// All tags rendered in the same tick share one request.
const flush = async () => {
  const ips = [...queued];
  queued = new Set();
  timer = undefined;
  try {
    // Plain fetch on purpose: a failed background lookup must not pop an error toast,
    // the tag simply stays without its note.
    const res = await fetch('/api/v1/ip/lookup', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json', Authorization: `Bearer ${localStorage.getItem('token') || ''}` },
      body: JSON.stringify({ ips }),
    });
    if (!res.ok) return;
    const data: Record<string, IpInfo> = (await res.json()).data || {};
    for (const [ip, info] of Object.entries(data)) {
      cache.set(ip, info);
      waiting.get(ip)?.forEach((notify) => notify(info));
      waiting.delete(ip);
    }
  } catch {
    // offline or an older backend without this endpoint
  }
};

export const useIpInfo = (ip?: string): IpInfo | undefined => {
  const [info, setInfo] = useState<IpInfo | undefined>(ip ? cache.get(ip) : undefined);

  useEffect(() => {
    if (!ip) {
      setInfo(undefined);
      return;
    }
    const known = cache.get(ip);
    if (known) {
      setInfo(known);
      return;
    }
    setInfo(undefined);
    const listeners = waiting.get(ip) || new Set();
    listeners.add(setInfo);
    waiting.set(ip, listeners);
    queued.add(ip);
    if (!timer) timer = setTimeout(flush, 30);
    return () => {
      listeners.delete(setInfo);
    };
  }, [ip]);

  return info;
};
