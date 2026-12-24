// The keyboard's height on Android, for screens with a text box at the
// bottom. The app draws edge to edge (Android 15+ requires it), so Android
// no longer shrinks the window for the keyboard (adjustResize does nothing)
// and KeyboardAvoidingView's 'height' mode has nothing to measure against.
// React Native's keyboardDidShow height already leaves out the navigation
// bar, which the root SafeAreaView pads for, so it's exactly what to add.
// 0 elsewhere: iOS uses KeyboardAvoidingView, the web needs nothing.
import {useEffect, useState} from 'react';
import {Keyboard, Platform} from 'react-native';

export function useKeyboardHeight(): number {
  const [height, setHeight] = useState(0);
  useEffect(() => {
    if (Platform.OS !== 'android') {
      return;
    }
    const show = Keyboard.addListener('keyboardDidShow', e => setHeight(e.endCoordinates.height));
    const hide = Keyboard.addListener('keyboardDidHide', () => setHeight(0));
    return () => {
      show.remove();
      hide.remove();
    };
  }, []);
  return height;
}
