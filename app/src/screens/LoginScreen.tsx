import React, {useState} from 'react';
import {KeyboardAvoidingView, Platform, StyleSheet, Text, View} from 'react-native';

import {login} from '../api';
import {Button, Field} from '../components/ui';
import {normalizeServer, settingsStore} from '../settings';
import {useTheme} from '../theme';
import {Wordmark} from '../components/Logo';

// On the web the app is served by the server itself, so that's the default.
const defaultServer = Platform.OS === 'web' && typeof window !== 'undefined' ? window.location.origin : '';

export default function LoginScreen({onSignedIn}: {onSignedIn: (server: string, token: string) => void}): React.JSX.Element {
  const t = useTheme();
  // The server signed in to last stays filled in after a sign-out.
  const [server, setServer] = useState(() => settingsStore.get().server ?? defaultServer);
  const [password, setPassword] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');

  const submit = async () => {
    const url = normalizeServer(server);
    if (!url || !password) return;
    setBusy(true);
    setError('');
    try {
      onSignedIn(url, await login(url, password));
    } catch (e: any) {
      setError(e?.message ?? String(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <KeyboardAvoidingView behavior={Platform.OS === 'ios' ? 'padding' : undefined} style={[styles.root, {backgroundColor: t.bg}]}>
      <View style={styles.card}>
        <View style={styles.mark} accessibilityRole="header" accessibilityLabel="sippy">
          <Wordmark height={40} />
        </View>
        <Text style={[styles.sub, {color: t.textMuted}]}>Your VoIP.ms line, on your own server.</Text>
        <Field
          label="Server"
          value={server}
          onChangeText={setServer}
          placeholder="https://sippy.example.com"
          autoCapitalize="none"
          autoCorrect={false}
          keyboardType="url"
        />
        <Field
          label="Password"
          value={password}
          onChangeText={setPassword}
          secureTextEntry
          onSubmitEditing={submit}
          autoCapitalize="none"
        />
        {error ? <Text style={[styles.error, {color: t.danger}]}>{error}</Text> : null}
        <Button title="Sign in" onPress={submit} busy={busy} disabled={!server || !password} />
      </View>
    </KeyboardAvoidingView>
  );
}

const styles = StyleSheet.create({
  mark: {marginBottom: 10},
  root: {flex: 1, justifyContent: 'center', alignItems: 'center', padding: 24},
  card: {width: '100%', maxWidth: 380},
  sub: {fontSize: 15, marginBottom: 28},
  error: {marginBottom: 12, fontSize: 14},
});
