// Pick pictures to send as an MMS (Android: the system photo picker).
import {launchImageLibrary} from 'react-native-image-picker';

import type {Attachment} from './api';

export interface Picked extends Attachment {
  preview: string; // a URI to show before sending
}

/** VoIP.ms takes up to 1300 KB per attachment; stay under it. */
export const MAX_BYTES = 1200 * 1024;

export async function pickPictures(limit: number): Promise<Picked[]> {
  const r = await launchImageLibrary({
    mediaType: 'photo',
    selectionLimit: limit,
    includeBase64: true,
    maxWidth: 1600,
    maxHeight: 1600,
    quality: 0.7,
  });
  if (r.didCancel) return [];
  if (r.errorCode) throw new Error(r.errorMessage ?? r.errorCode);
  const out: Picked[] = [];
  for (const a of r.assets ?? []) {
    if (!a.base64) continue;
    if ((a.base64.length * 3) / 4 > MAX_BYTES) throw new Error('That picture is too big to send, even shrunk.');
    out.push({type: a.type ?? 'image/jpeg', data: a.base64, preview: a.uri ?? ''});
  }
  return out;
}
