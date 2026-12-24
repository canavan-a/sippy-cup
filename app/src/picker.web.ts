// Pick pictures to send as an MMS (web: a file input; big photos are shrunk
// to JPEG in a canvas so they fit VoIP.ms's limit).
import type {Attachment} from './api';

export interface Picked extends Attachment {
  preview: string;
}

export const MAX_BYTES = 1200 * 1024;

function chooseFiles(limit: number): Promise<File[]> {
  return new Promise(resolve => {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'image/*';
    input.multiple = limit > 1;
    input.onchange = () => resolve(Array.from(input.files ?? []).slice(0, limit));
    input.click();
  });
}

function readAsDataURL(blob: Blob): Promise<string> {
  return new Promise((resolve, reject) => {
    const r = new FileReader();
    r.onload = () => resolve(String(r.result));
    r.onerror = () => reject(r.error);
    r.readAsDataURL(blob);
  });
}

async function shrink(file: File): Promise<Blob> {
  if (file.size <= MAX_BYTES && file.type !== 'image/heic') return file;
  const img = await createImageBitmap(file);
  for (const [side, quality] of [
    [1600, 0.8],
    [1280, 0.7],
    [1024, 0.6],
    [800, 0.5],
  ]) {
    const scale = Math.min(1, side / Math.max(img.width, img.height));
    const canvas = document.createElement('canvas');
    canvas.width = Math.round(img.width * scale);
    canvas.height = Math.round(img.height * scale);
    canvas.getContext('2d')!.drawImage(img, 0, 0, canvas.width, canvas.height);
    const blob: Blob | null = await new Promise(r => canvas.toBlob(r, 'image/jpeg', quality));
    if (blob && blob.size <= MAX_BYTES) return blob;
  }
  throw new Error(`${file.name} is too big to send, even shrunk.`);
}

export async function pickPictures(limit: number): Promise<Picked[]> {
  const files = await chooseFiles(limit);
  const out: Picked[] = [];
  for (const f of files) {
    const blob = await shrink(f);
    const url = await readAsDataURL(blob);
    out.push({type: blob.type || 'image/jpeg', data: url.slice(url.indexOf(',') + 1), preview: url});
  }
  return out;
}
