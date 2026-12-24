import React from 'react';
import {Pressable, ScrollView, StyleSheet, Text, View} from 'react-native';

import CallReadiness from '../components/CallReadiness';
import {AppHeader, Button, STATUS_LABEL, statusColor} from '../components/ui';
import {formatNumber} from '../format';
import {useSettings} from '../settings';
import {useStore} from '../store';
import {useTheme} from '../theme';
import {updates, useUpdates} from '../updates';

export default function SettingsScreen({onBack, onSignOut}: {onBack: () => void; onSignOut: () => void}): React.JSX.Element {
  const t = useTheme();
  const settings = useSettings();
  const lines = useStore(s => s.lines);
  const connected = useStore(s => s.connected);

  const Row = ({k, v}: {k: string; v?: string}) => (
    <View style={[styles.row, {borderBottomColor: t.border}]}>
      <Text style={{color: t.textMuted, fontSize: 13}}>{k}</Text>
      <Text style={{color: t.text, flexShrink: 1, textAlign: 'right', fontSize: 13}} selectable>
        {v || '—'}
      </Text>
    </View>
  );

  return (
    <View style={styles.root}>
      <AppHeader title="Settings" onBack={onBack} />
      <ScrollView contentContainerStyle={styles.content}>
        <Text style={[styles.section, {color: t.textMuted}]}>{lines.length > 1 ? `Your numbers (${lines.length})` : 'Your number'}</Text>
        {lines.length === 0 ? (
          <Text style={{color: t.textMuted}}>No numbers are set up on the server yet (SIPPYCUP_SIP_USER, SIPPYCUP_LINE2_…).</Text>
        ) : null}
        {lines.map(l => (
          <View key={l.id} style={[styles.card, {backgroundColor: t.surface, borderColor: t.border}]}>
            <View style={styles.cardHead}>
              <View style={{flex: 1}}>
                <Text style={[styles.cardTitle, {color: t.text}]}>{l.name || formatNumber(l.id)}</Text>
                {l.name ? <Text style={{color: t.textMuted, fontSize: 13}}>{formatNumber(l.id)}</Text> : null}
              </View>
              {connected && l.status === 'registered' ? null : (
              <View style={[styles.pill, {borderColor: statusColor(t, l.status, connected)}]}>
                <View style={[styles.dot, {backgroundColor: statusColor(t, l.status, connected)}]} />
                <Text style={{color: statusColor(t, l.status, connected), fontSize: 12, fontWeight: '700'}}>
                  {connected ? STATUS_LABEL[l.status] : 'Server offline'}
                </Text>
              </View>
              )}
            </View>
            <Row k="Sub account" v={l.user} />
            <Row k="VoIP.ms server" v={l.server} />
            <Row k="Contact" v={l.contact} />
            <Row k="Since" v={new Date(l.since).toLocaleString()} />
            {l.error ? <Text style={[styles.err, {color: t.danger}]}>{l.error}</Text> : null}
          </View>
        ))}
        <Text style={[styles.note, {color: t.textMuted}]}>
          Numbers are set on the server: one VoIP.ms sub account each (SIPPYCUP_LINE2_NAME, _DID, _SIP_USER, _SIP_PASSWORD_FILE, …).
        </Text>

        <Text style={[styles.section, {color: t.textMuted}]}>Calls on this device</Text>
        <CallReadiness />

        <Text style={[styles.section, {color: t.textMuted}]}>App</Text>
        <Row k="Server" v={settings.server ?? undefined} />
        <Updates />
        <Button title="Sign out" kind="danger" onPress={onSignOut} style={{marginTop: 28}} />
      </ScrollView>
    </View>
  );
}

/** App updates: sideloaded Android only (nothing on the web). */
function Updates(): React.JSX.Element | null {
  const t = useTheme();
  const u = useUpdates();
  if (!u.supported) return null;
  const line = u.checking
    ? 'Checking for updates…'
    : u.available && u.latest
      ? `Update available: v${u.latest.version} (you have v${u.current})`
      : u.current
        ? `Up to date: v${u.current}`
        : 'Version unknown';
  return (
    <View style={{marginTop: 20, gap: 10}}>
      <View style={[styles.row, {borderBottomColor: t.border}]}>
        <Text style={{color: t.textMuted, fontSize: 13}}>App version</Text>
        <Text style={{color: u.available ? t.primary : t.text, fontSize: 13, flexShrink: 1, textAlign: 'right'}}>{line}</Text>
      </View>
      {u.available && u.latest ? (
        <Button title={u.busy ? 'Working…' : `Update to v${u.latest.version}`} onPress={() => void updates.install()} busy={u.busy} />
      ) : (
        <Button title="Check for updates" kind="plain" onPress={() => void updates.check({force: true})} busy={u.checking} />
      )}
      {u.latest && !u.available ? (
        <Button title="Reinstall this version" kind="plain" onPress={() => void updates.install()} busy={u.busy} />
      ) : null}
      {u.status ? <Text style={{color: t.textMuted, fontSize: 13}}>{u.status}</Text> : null}
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  content: {padding: 16, paddingBottom: 48},
  section: {fontSize: 12, fontWeight: '800', textTransform: 'uppercase', letterSpacing: 0.8, marginTop: 22, marginBottom: 8},
  card: {borderWidth: 1, borderRadius: 12, paddingHorizontal: 14, paddingTop: 12, paddingBottom: 6, marginBottom: 10},
  cardHead: {flexDirection: 'row', alignItems: 'center', gap: 10, marginBottom: 4},
  cardTitle: {fontSize: 16, fontWeight: '800'},
  row: {flexDirection: 'row', justifyContent: 'space-between', gap: 16, paddingVertical: 8, borderBottomWidth: StyleSheet.hairlineWidth},
  pill: {flexDirection: 'row', alignItems: 'center', gap: 6, borderWidth: 1, borderRadius: 99, paddingHorizontal: 8, paddingVertical: 3},
  dot: {width: 7, height: 7, borderRadius: 4},
  err: {marginTop: 8, fontSize: 13},
  note: {fontSize: 12, marginTop: 2},
});
