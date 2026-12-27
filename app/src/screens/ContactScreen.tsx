// One person (a number): its name, a deliberate Call button and Text, and
// the calls with them. Tapping a recent call lands here instead of calling
// straight away; it's also where a number gets its name.
import React, {useState} from 'react';
import {Pressable, ScrollView, StyleSheet, Text, TextInput, View} from 'react-native';

import FromLine from '../components/FromLine';
import {Icon, IconName} from '../components/Icon';
import {AppHeader, Avatar, Button} from '../components/ui';
import {formatNumber, shortTime} from '../format';
import {lineName} from '../lines';
import {phone, usePhone} from '../phone';
import {store, ThreadRef, useContactName, useStore} from '../store';
import {useTheme} from '../theme';
import {describe} from './HomeScreen';

export default function ContactScreen({
  peer,
  line: initialLine,
  onBack,
  onText,
}: {
  peer: string;
  // The line to call from at first (the one the call was on).
  line: string;
  onBack: () => void;
  onText: (t: ThreadRef) => void;
}): React.JSX.Element {
  const t = useTheme();
  const name = useContactName(peer);
  const lines = useStore(s => s.lines);
  const calls = useStore(s => s.calls).filter(c => c.peer === peer);
  const inCall = usePhone().phase !== 'idle';
  const [line, setLine] = useState(initialLine || lines[0]?.id || '');
  const [editing, setEditing] = useState(false);
  const [draft, setDraft] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const callable = peer.startsWith('+');
  const number = peer === 'anonymous' ? 'Unknown caller' : formatNumber(peer);

  const edit = () => {
    setDraft(name ?? '');
    setError('');
    setEditing(true);
  };
  const save = async (value: string) => {
    setBusy(true);
    setError('');
    try {
      await store.setContact(peer, value);
      setEditing(false);
    } catch (e) {
      setError((e as Error).message || String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <View style={styles.root}>
      <AppHeader title="" onBack={onBack} />
      <ScrollView contentContainerStyle={styles.content} keyboardShouldPersistTaps="handled">
        <View style={styles.who}>
          <Avatar peer={peer} size={72} />
          {editing ? (
            <View style={styles.editRow}>
              <TextInput
                autoFocus
                value={draft}
                onChangeText={setDraft}
                placeholder="Name"
                placeholderTextColor={t.textMuted}
                maxLength={80}
                returnKeyType="done"
                onSubmitEditing={() => void save(draft)}
                style={[styles.input, {color: t.text, backgroundColor: t.surface, borderColor: t.border}]}
                accessibilityLabel="Name"
              />
              <View style={styles.editButtons}>
                {name ? <Button title="Remove" kind="plain" onPress={() => void save('')} disabled={busy} /> : null}
                <View style={{flex: 1}} />
                <Button title="Cancel" kind="plain" onPress={() => setEditing(false)} disabled={busy} />
                <Button title="Save" onPress={() => void save(draft)} busy={busy} />
              </View>
              {error ? <Text style={{color: t.danger, fontSize: 13}}>{error}</Text> : null}
            </View>
          ) : (
            <>
              {callable ? (
                <Pressable onPress={edit} style={styles.nameRow} accessibilityRole="button" accessibilityLabel={name ? `Rename ${name}` : 'Add a name'} hitSlop={8}>
                  <Text style={[name ? styles.name : styles.addName, {color: name ? t.text : t.textMuted}]} numberOfLines={1}>
                    {name ?? 'Add a name'}
                  </Text>
                  <Icon name="edit" size={15} color={t.textMuted} />
                </Pressable>
              ) : null}
              <Text style={[styles.number, {color: name ? t.textMuted : t.text}, !name && styles.numberBig]} selectable>
                {number}
              </Text>
            </>
          )}
        </View>

        {callable ? (
          <View style={styles.actions}>
            {lines.length > 1 ? <FromLine line={line} onChange={setLine} verb="Call from" /> : null}
            <View style={styles.buttons}>
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`Call ${name ?? number}`}
                disabled={inCall || !line}
                onPress={() => void phone.dial(peer, line)}
                style={({pressed}) => [styles.call, {backgroundColor: t.success, opacity: inCall || !line ? 0.5 : pressed ? 0.85 : 1}]}>
                <Icon name="phone" size={20} color="#fff" />
                <Text style={styles.callText}>Call</Text>
              </Pressable>
              <Pressable
                accessibilityRole="button"
                accessibilityLabel={`Text ${name ?? number}`}
                onPress={() => onText({line, peer})}
                style={({pressed}) => [styles.text, {backgroundColor: pressed ? t.surfaceAlt : t.surface}]}>
                <Icon name="message" size={20} color={t.text} />
                <Text style={[styles.textText, {color: t.text}]}>Text</Text>
              </Pressable>
            </View>
          </View>
        ) : null}

        {calls.length ? (
          <>
            <Text style={[styles.section, {color: t.textMuted}]}>Calls</Text>
            {calls.slice(0, 50).map(c => {
              const bad = c.status === 'missed' || c.status === 'failed';
              const icon: IconName = c.status === 'missed' ? 'phone-missed' : c.direction === 'in' ? 'phone-in' : 'phone-out';
              return (
                <View key={c.id} style={styles.callRow}>
                  <Icon name={icon} size={15} color={bad ? t.danger : t.textMuted} />
                  <Text style={[styles.callDesc, {color: bad ? t.danger : t.text}]} numberOfLines={1}>
                    {describe(c)}
                    {lines.length > 1 ? <Text style={{color: t.textMuted}}> · {lineName(lines, c.line)}</Text> : null}
                  </Text>
                  <Text style={{color: t.textMuted, fontSize: 12}}>{shortTime(c.startedAt)}</Text>
                </View>
              );
            })}
          </>
        ) : null}
      </ScrollView>
    </View>
  );
}

const styles = StyleSheet.create({
  root: {flex: 1},
  content: {padding: 20, paddingTop: 4, paddingBottom: 48, width: '100%', maxWidth: 560, alignSelf: 'center'},
  who: {alignItems: 'center', gap: 6, marginBottom: 24},
  nameRow: {flexDirection: 'row', alignItems: 'center', gap: 8, marginTop: 10, maxWidth: '100%'},
  name: {fontSize: 24, fontWeight: '800', flexShrink: 1},
  addName: {fontSize: 15, fontWeight: '600'},
  number: {fontSize: 16, fontVariant: ['tabular-nums']},
  numberBig: {fontSize: 26, fontWeight: '800', color: undefined},
  editRow: {alignSelf: 'stretch', gap: 10, marginTop: 12},
  input: {borderWidth: 1, borderRadius: 10, paddingHorizontal: 12, paddingVertical: 10, fontSize: 18, textAlign: 'center'},
  editButtons: {flexDirection: 'row', gap: 8, alignItems: 'center'},
  actions: {gap: 12, marginBottom: 28},
  buttons: {flexDirection: 'row', gap: 12},
  call: {flex: 1, flexDirection: 'row', gap: 10, alignItems: 'center', justifyContent: 'center', height: 52, borderRadius: 26},
  callText: {color: '#fff', fontSize: 17, fontWeight: '800'},
  text: {flex: 1, flexDirection: 'row', gap: 10, alignItems: 'center', justifyContent: 'center', height: 52, borderRadius: 26},
  textText: {fontSize: 17, fontWeight: '700'},
  section: {fontSize: 12, fontWeight: '700', textTransform: 'uppercase', letterSpacing: 0.6, marginBottom: 6},
  callRow: {flexDirection: 'row', alignItems: 'center', gap: 10, paddingVertical: 10},
  callDesc: {flex: 1, fontSize: 14},
});
