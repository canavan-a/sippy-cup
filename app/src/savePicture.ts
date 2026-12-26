// Save a received picture to the phone's gallery (android/…/PictureModule.kt).
import {NativeModules} from 'react-native';

export async function savePicture(url: string, id: string, type: string): Promise<void> {
  const M = NativeModules.SippyPicture;
  if (!M) throw new Error("saving isn't supported in this build");
  await M.save(url, `sippy-${id}`, type);
}
