// Save a picture (web: a browser download).
export async function savePicture(url: string, id: string, type: string): Promise<void> {
  const res = await fetch(url);
  if (!res.ok) throw new Error(`the server answered ${res.status}`);
  const href = URL.createObjectURL(await res.blob());
  const a = document.createElement('a');
  a.href = href;
  a.download = `sippy-${id}.${type.split('/')[1]?.replace('jpeg', 'jpg') ?? 'jpg'}`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(href), 60_000);
}
