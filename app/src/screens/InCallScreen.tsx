import React, {useEffect, useState} from 'react';
import {Animated, Easing, Pressable, StyleSheet, Text, View} from 'react-native';

import {Icon, IconName} from '../components/Icon';
import {PixelField} from '../components/PixelField';
import {OtherCalls} from '../components/CallBar';
import {formatNumber} from '../format';
import {lineName} from '../lines';
import {nativeCall} from '../nativeCall';
import {phone, usePhone} from '../phone';
import {useContactName, useStore} from '../store';
import {Theme, useTheme} from '../theme';

const KEYS = ['1', '2', '3', '4', '5', '6', '7', '8', '9', '*', '0', '#'];

/** Full screen over the app while a call rings, connects or is on. */
export default function InCallScreen(): React.JSX.Element | null {
  const t = useTheme();
  const call = usePhone();
  const name = useContactName(call.peer);
  const lines = useStore(s => s.lines);
  const [, tick] = useState(0);
  const [keypad, setKeypad] = useState(false);
  const [typed, setTyped] = useState('');
  const pulse = React.useRef(new Animated.Value(0)).current;

  useEffect(() => {
    if (call.phase !== 'active') return;
    const id = setInterval(() => tick(n => n + 1), 1000);
    return () => clearInterval(id);
  }, [call.phase]);

  useEffect(() => {
    if (call.phase === 'idle') {
      setKeypad(false);
      setTyped('');
    }
  }, [call.phase]);

  useEffect(() => {
    if (call.phase !== 'ringing') return;
    const loop = Animated.loop(
      Animated.timing(pulse, {toValue: 1, duration: 1400, easing: Easing.out(Easing.ease), useNativeDriver: true}),
    );
    loop.start();
    return () => {
      loop.stop();
      pulse.setValue(0);
    };
  }, [call.phase, pulse]);

  if (call.phase === 'idle') return null;
  // Shrunk: App shows the CallBar instead. Ringing always shows in full.
  // A call that just ended never holds the screen: the bar says so instead.
  if ((call.minimized && call.phase !== 'ringing') || call.phase === 'ended') return null;

  let status = '';
  switch (call.phase) {
    case 'ringing':
      status = 'Incoming call';
      break;
    case 'connecting':
      status = 'Connecting…';
      break;
    case 'dialing':
      status = 'Calling…';
      break;
    case 'active': {
      if (call.audioDown) {
        status = 'Reconnecting…';
        break;
      }
      const s = Math.floor((Date.now() - (call.answeredAt ?? Date.now())) / 1000);
      status = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
      break;
    }
  }

  const ring = {
    transform: [{scale: pulse.interpolate({inputRange: [0, 1], outputRange: [1, 1.8]})}],
    opacity: pulse.interpolate({inputRange: [0, 1], outputRange: [0.5, 0]}),
  };

  return (
    <View style={[StyleSheet.absoluteFill, styles.root, {backgroundColor: t.bg}]}>
      <PixelField />
      <View style={styles.othersTop}>
        <OtherCalls />
      </View>
      {call.phase !== 'ringing' ? (
        <Pressable
          onPress={() => phone.minimize(true)}
          accessibilityRole="button"
          accessibilityLabel="Minimize call"
          hitSlop={10}
          style={({pressed}) => [styles.minimize, {backgroundColor: pressed ? t.surfaceAlt : 'transparent'}]}>
          <Icon name="chevron-down" size={26} color={t.textMuted} />
        </Pressable>
      ) : null}
      <View style={styles.top}>
        <View style={styles.avatarWrap}>
          {call.phase === 'ringing' ? <Animated.View style={[styles.avatar, styles.ring, {backgroundColor: t.success}, ring]} /> : null}
          <View style={[styles.avatar, {backgroundColor: t.surfaceAlt}]}>
            <Icon name="phone" size={40} color={t.textMuted} />
          </View>
        </View>
        <Text style={[styles.peer, {color: t.text}]} selectable>
          {call.peer === 'anonymous' ? 'Unknown caller' : (name ?? formatNumber(call.peer))}
        </Text>
        {name ? <Text style={{color: t.textMuted, fontSize: 15}}>{formatNumber(call.peer)}</Text> : null}
        {lines.length > 1 && call.line ? (
          <View style={styles.line}>
            <Text style={{color: t.textMuted, fontSize: 13}}>
              {call.direction === 'in' ? 'Call to ' : 'Calling from '}
              <Text style={{color: t.text, fontWeight: '700'}}>{lineName(lines, call.line)}</Text>
            </Text>
          </View>
        ) : null}
        <Text style={[styles.status, {color: t.text}]}>{status}</Text>
        {call.recording ? (
          <View style={styles.recording}>
            <View style={[styles.recordDot, {backgroundColor: t.danger}]} />
            <Text style={{color: t.textMuted, fontSize: 13}}>Recording. They aren't told, so make sure they agree.</Text>
          </View>
        ) : call.recordError ? (
          <Text style={{color: t.danger, fontSize: 13}}>{call.recordError}</Text>
        ) : null}
        {keypad && typed ? <Text style={[styles.typed, {color: t.textMuted}]}>{typed}</Text> : null}
      </View>

      {call.phase === 'ringing' ? (
        <View style={styles.ringRow}>
          <Round t={t} icon="phone-off" label="Decline" color={t.danger} onPress={() => phone.hangup()} big />
          {/* Stop ringing here only: your other devices keep ringing. */}
          <Round t={t} icon="close" label="Ignore" onPress={() => phone.ignore()} big />
          <Round t={t} icon="phone" label="Answer" color={t.success} onPress={() => phone.answer()} big />
        </View>
      ) : (
        <View style={styles.controls}>
          {keypad ? (
            <View style={styles.keypad}>
              {KEYS.map(k => (
                <Pressable
                  key={k}
                  onPress={() => {
                    nativeCall.keyTone(k);
                    setTyped(s => (s + k).slice(-20));
                    phone.dtmf(k);
                  }}
                  style={({pressed}) => [styles.key, {backgroundColor: pressed ? t.surfaceAlt : t.surface}]}>
                  <Text style={[styles.keyText, {color: t.text}]}>{k}</Text>
                </Pressable>
              ))}
            </View>
          ) : null}
          <View style={styles.row}>
            <Round t={t} icon={call.muted ? 'mic-off' : 'mic'} label={call.muted ? 'Unmute' : 'Mute'} on={call.muted} onPress={phone.toggleMute} />
            <Round t={t} icon="keypad" label={keypad ? 'Hide keys' : 'Keypad'} on={keypad} disabled={call.phase !== 'active'} onPress={() => setKeypad(k => !k)} />
            <Round t={t} icon="record" label={call.recording ? 'Stop rec' : 'Record'} on={call.recording} disabled={call.phase !== 'active'} onPress={() => void phone.toggleRecord()} />
            {nativeCall.canChooseSpeaker ? <Round t={t} icon="speaker" label="Speaker" on={call.speaker} onPress={phone.toggleSpeaker} /> : null}
          </View>
          <Round t={t} icon="phone-off" label="Hang up" color={t.danger} onPress={() => phone.hangup()} big />
        </View>
      )}
    </View>
  );
}

const styles = StyleSheet.create({
  root: {justifyContent: 'space-between', alignItems: 'center', paddingVertical: 48, paddingHorizontal: 24, zIndex: 10},
  top: {alignItems: 'center', gap: 10, marginTop: 24},
  othersTop: {position: 'absolute', top: 60, left: 0, right: 0},
  minimize: {position: 'absolute', top: 12, left: 12, width: 44, height: 44, borderRadius: 22, alignItems: 'center', justifyContent: 'center'},
  avatarWrap: {width: 96, height: 96, alignItems: 'center', justifyContent: 'center', marginBottom: 12},
  avatar: {width: 96, height: 96, borderRadius: 48, alignItems: 'center', justifyContent: 'center'},
  ring: {position: 'absolute'},
  line: {marginTop: 2},
  ringRow: {flexDirection: 'row', gap: 36, alignItems: 'flex-start'},
  round: {alignItems: 'center', gap: 6},
  roundBtn: {alignItems: 'center', justifyContent: 'center'},
  peer: {fontSize: 30, fontWeight: '600'},
  status: {fontSize: 17},
  recording: {flexDirection: 'row', alignItems: 'center', gap: 6},
  recordDot: {width: 8, height: 8, borderRadius: 4},
  typed: {fontSize: 20, letterSpacing: 2},
  controls: {alignItems: 'center', gap: 20},
  row: {flexDirection: 'row', gap: 14},
  keypad: {flexDirection: 'row', flexWrap: 'wrap', width: 240, gap: 10, justifyContent: 'center'},
  key: {width: 68, height: 52, borderRadius: 26, alignItems: 'center', justifyContent: 'center'},
  keyText: {fontSize: 22},
});

/** A round call button with its label under it. */
function Round({t, icon, label, onPress, color, on, big, disabled}: {t: Theme; icon: IconName; label: string; onPress: () => void; color?: string; on?: boolean; big?: boolean; disabled?: boolean}) {
  const size = big ? 72 : 60;
  const bg = color ?? (on ? t.text : t.surfaceAlt);
  const fg = color ? '#fff' : on ? t.bg : t.text;
  return (
    <View style={[styles.round, {opacity: disabled ? 0.4 : 1}]}>
      <Pressable
        accessibilityRole="button"
        accessibilityLabel={label}
        disabled={disabled}
        onPress={onPress}
        style={({pressed}) => [styles.roundBtn, {width: size, height: size, borderRadius: size / 2, backgroundColor: bg, opacity: pressed ? 0.8 : 1}]}>
        <Icon name={icon} size={big ? 30 : 24} color={fg} />
      </Pressable>
      <Text style={{color: t.textMuted, fontSize: 12}}>{label}</Text>
    </View>
  );
}
