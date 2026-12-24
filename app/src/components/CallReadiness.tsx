import React, {useCallback, useEffect, useState} from 'react';
import {AppState, StyleSheet, Text, View} from 'react-native';

import {CallPermissions, nativeCall} from '../nativeCall';
import {useTheme} from '../theme';
import {Button} from './ui';

/**
 * What still stands between this device and ringing for calls, with a
 * button to fix each. compact: just the first problem (for the Calls tab).
 */
export default function CallReadiness({compact}: {compact?: boolean}): React.JSX.Element | null {
  const t = useTheme();
  const [p, setP] = useState<CallPermissions | null>(null);

  const refresh = useCallback(() => {
    nativeCall.permissions().then(setP).catch(() => {});
  }, []);

  useEffect(() => {
    refresh();
    // Back from the system settings screen: look again.
    const sub = AppState.addEventListener('change', s => s === 'active' && refresh());
    return () => sub.remove();
  }, [refresh]);

  if (!p) return null;
  const items: {ok: boolean; label: string; why: string; fix: () => unknown}[] = [
    {ok: p.mic, label: 'Microphone', why: 'needed to talk on calls', fix: async () => (await nativeCall.fixMic(), refresh())},
    {ok: p.notifications, label: 'Notifications', why: 'so calls can ring when the app isn’t open', fix: async () => (await nativeCall.fixNotifications(), setTimeout(refresh, 1500))},
    {ok: p.fullScreen, label: 'Full-screen calls', why: 'so a call shows over the lock screen', fix: nativeCall.fixFullScreen},
    {ok: p.battery, label: 'Battery: unrestricted', why: 'so Android doesn’t put the call listener to sleep', fix: nativeCall.fixBattery},
  ];
  const todo = items.filter(i => !i.ok);
  if (compact) {
    if (!todo.length) return null;
    const i = todo[0];
    return (
      <View style={[styles.banner, {backgroundColor: t.warningBg}]}>
        <Text style={{color: t.warning, flex: 1, fontSize: 13}}>
          Turn on {i.label.toLowerCase()}: {i.why}.
        </Text>
        <Button title="Fix" kind="plain" onPress={() => void i.fix()} style={styles.fix} />
      </View>
    );
  }
  return (
    <View>
      {items.map(i => (
        <View key={i.label} style={[styles.row, {borderBottomColor: t.border}]}>
          <View style={{flex: 1}}>
            <Text style={{color: t.text}}>{i.label}</Text>
            <Text style={{color: t.textMuted, fontSize: 12}}>{i.why}</Text>
          </View>
          {i.ok ? <Text style={{color: t.success}}>On</Text> : <Button title="Turn on" kind="plain" onPress={() => void i.fix()} style={styles.fix} />}
        </View>
      ))}
    </View>
  );
}

const styles = StyleSheet.create({
  banner: {flexDirection: 'row', alignItems: 'center', gap: 10, margin: 12, padding: 10, borderRadius: 8},
  fix: {paddingVertical: 6, paddingHorizontal: 12},
  row: {flexDirection: 'row', alignItems: 'center', gap: 12, paddingVertical: 10, borderBottomWidth: StyleSheet.hairlineWidth},
});
