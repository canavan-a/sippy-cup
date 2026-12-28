// A call shrunk out of the way: a bar across the top of the app while you
// text or look around. Tap it for the full call screen; hang up from here.
import React, {useEffect, useState} from 'react';
import {Pressable, StyleSheet, Text, View} from 'react-native';

import {formatNumber} from '../format';
import {phone, usePhone} from '../phone';
import {lineName} from '../lines';
import {useContactName, useStore} from '../store';
import {useTheme} from '../theme';
import {Icon} from './Icon';

export default function CallBar(): React.JSX.Element | null {
  const t = useTheme();
  const call = usePhone();
  const name = useContactName(call.peer);
  const [, tick] = useState(0);
  useEffect(() => {
    if (call.phase !== 'active' || !call.minimized) return;
    const id = setInterval(() => tick(n => n + 1), 1000);
    return () => clearInterval(id);
  }, [call.phase, call.minimized]);

  // Shown while a call is shrunk, and for a moment after any call ends.
  if (call.phase === 'idle' || call.phase === 'ringing' || (!call.minimized && call.phase !== 'ended')) return null;

  const who = call.peer === 'anonymous' ? 'Unknown caller' : (name ?? formatNumber(call.peer));
  let status: string;
  if (call.phase === 'active' && call.audioDown) status = 'Reconnecting…';
  else if (call.phase === 'active') {
    const s = Math.floor((Date.now() - (call.answeredAt ?? Date.now())) / 1000);
    status = `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  } else if (call.phase === 'ended') status = call.reason ?? 'Call ended';
  else status = call.phase === 'dialing' ? 'Calling…' : 'Connecting…';

  return (
    <View style={[styles.bar, {backgroundColor: t.surfaceAlt}]}>
      <Pressable
        style={styles.main}
        onPress={() => (call.phase === 'ended' ? phone.dismiss() : phone.minimize(false))}
        accessibilityRole="button"
        accessibilityLabel={call.phase === 'ended' ? `Call with ${who} ended. Dismiss` : `Call with ${who}, ${status}. Open`}>
        <View style={[styles.live, {backgroundColor: call.phase === 'ended' ? t.textMuted : t.success}]} />
        {call.recording ? <Icon name="record" size={15} color={t.danger} /> : null}
        {call.muted ? <Icon name="mic-off" size={15} color={t.textMuted} /> : null}
        <Text style={[styles.who, {color: t.text}]} numberOfLines={1}>
          {who}
        </Text>
        <Text style={[styles.status, {color: t.textMuted}]}>{status}</Text>
        <Text style={[styles.open, {color: t.textMuted}]}>{call.phase === 'ended' ? 'Dismiss' : 'Tap to return'}</Text>
      </Pressable>
      {call.phase !== 'ended' ? (
        <Pressable onPress={() => phone.hangup()} accessibilityRole="button" accessibilityLabel="Hang up" hitSlop={8} style={styles.hangup}>
          <Icon name="phone-off" size={16} color="#fff" />
        </Pressable>
      ) : null}
    </View>
  );
}

const styles = StyleSheet.create({
  bar: {flexDirection: 'row', alignItems: 'center', paddingLeft: 16, paddingRight: 8, minHeight: 44, gap: 8},
  main: {flex: 1, flexDirection: 'row', alignItems: 'center', gap: 10, paddingVertical: 10, minWidth: 0},
  live: {width: 8, height: 8, borderRadius: 4},
  who: {flexShrink: 1, fontSize: 15, fontWeight: '700'},
  status: {fontSize: 14, fontVariant: ['tabular-nums']},
  open: {marginLeft: 'auto', fontSize: 12},
  others: {paddingHorizontal: 16, paddingVertical: 4, gap: 2},
  other: {flexDirection: 'row', alignItems: 'center', gap: 8, minHeight: 24},
  otherText: {flex: 1, fontSize: 13},
  hangup: {width: 34, height: 34, borderRadius: 17, alignItems: 'center', justifyContent: 'center', backgroundColor: '#d64561'},
});

/**
 * Calls going on elsewhere: on your other devices, or one ringing while
 * you're already on a call here (this device takes one call at a time, so
 * it can't pick that one up; another device can). Quiet, one line each.
 */
export function OtherCalls(): React.JSX.Element | null {
  const t = useTheme();
  const mine = usePhone();
  const calls = useStore(s => s.calls);
  const contacts = useStore(s => s.contacts);
  const lines = useStore(s => s.lines);
  const [, tick] = useState(0);
  const busy = mine.phase !== 'idle' && mine.phase !== 'ended';
  const others = calls.filter(
    c =>
      c.id !== mine.id &&
      (c.status === 'active' || c.status === 'dialing' || (c.status === 'ringing' && (busy || phone.isIgnored(c.id)))),
  );
  const anyActive = others.some(c => c.status === 'active');
  useEffect(() => {
    if (!anyActive) return;
    const id = setInterval(() => tick(n => n + 1), 1000);
    return () => clearInterval(id);
  }, [anyActive]);
  if (!others.length) return null;

  return (
    <View style={styles.others}>
      {others.map(c => {
        const who = c.peer === 'anonymous' ? 'Unknown caller' : (contacts[c.peer] ?? formatNumber(c.peer));
        let what: string;
        if (c.status === 'ringing') what = busy ? 'calling now · ringing your other devices' : 'ringing your other devices';
        else if (c.status === 'dialing') what = 'being called from another device';
        else {
          const s = Math.max(0, Math.floor((Date.now() - Date.parse(c.answeredAt ?? c.startedAt)) / 1000));
          what = `on another device · ${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
        }
        return (
          <View key={c.id} style={styles.other} accessibilityLabel={`${who}, ${what}`}>
            <View style={[styles.live, {backgroundColor: c.status === 'ringing' ? t.warning : t.success, opacity: 0.8}]} />
            <Text style={[styles.otherText, {color: t.textMuted}]} numberOfLines={1}>
              <Text style={{color: t.text, fontWeight: '600'}}>{who}</Text> {what}
              {lines.length > 1 ? ` · ${lineName(lines, c.line)}` : ''}
            </Text>
          </View>
        );
      })}
    </View>
  );
}
