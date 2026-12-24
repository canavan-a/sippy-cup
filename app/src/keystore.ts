// The sign-in on Android: the server's session token, in the Keystore via
// react-native-keychain. The password itself is never stored.
import * as Keychain from 'react-native-keychain';

const SERVICE = 'sippycup.session.v1';

export async function loadToken(): Promise<string | null> {
  try {
    const creds = await Keychain.getGenericPassword({service: SERVICE});
    return creds ? creds.password : null;
  } catch {
    return null;
  }
}

export async function saveToken(token: string | null): Promise<void> {
  if (!token) {
    await Keychain.resetGenericPassword({service: SERVICE}).catch(() => {});
    return;
  }
  await Keychain.setGenericPassword('sippycup', token, {
    service: SERVICE,
    accessible: Keychain.ACCESSIBLE.WHEN_UNLOCKED_THIS_DEVICE_ONLY,
    storage: Keychain.STORAGE_TYPE.AES,
  });
}
