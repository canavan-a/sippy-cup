// The launch: the cup alone in the middle, then s · i · p · p · y snap in
// one at a time (no fades: each letter is simply there, click click click),
// and the app takes over. The wordmark re-centres as it grows, a pixel step
// at a time, like the art it's made of.
import React, {useEffect, useMemo, useState} from 'react';
import {StyleSheet, View} from 'react-native';

import {ARTS, PixelArt, wordmark} from './Logo';

const WORD = 'sippy';
const CUP_ALONE_MS = 380; // the cup on its own first
const PER_LETTER_MS = 115; // the clicks
const HOLD_MS = 420; // the whole word, a moment, before the app

export default function Intro({onDone}: {onDone: () => void}): React.JSX.Element {
  const [n, setN] = useState(0);

  useEffect(() => {
    const timers = [...WORD].map((_, i) => setTimeout(() => setN(i + 1), CUP_ALONE_MS + i * PER_LETTER_MS));
    timers.push(setTimeout(onDone, CUP_ALONE_MS + WORD.length * PER_LETTER_MS + HOLD_MS));
    return () => timers.forEach(clearTimeout);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  const art = useMemo(() => wordmark(ARTS.straw, WORD.slice(0, n)), [n]);
  return (
    <View style={styles.root} accessibilityLabel="sippy" accessibilityRole="image">
      <PixelArt art={art} height={60} />
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1, alignItems: 'center', justifyContent: 'center'},
});
