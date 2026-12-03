import { timestampDate } from '@bufbuild/protobuf/wkt';
import { Alert, Box, Button, Field, HStack, Heading, Input, Stack, Text } from '@chakra-ui/react';
import { useEffect, useState } from 'react';
import { extension, useStatus } from '../client';
import { State, type Status } from '../gen/san/remote/extension/v1/extension_pb';
import { type Settings, extensionPage, loadSettings, normalizeServer, saveSettings, userScriptsAllowed } from '../settings';
import { StatusBadge } from '../ui';

export function App() {
  const status = useStatus();
  const [saved, setSaved] = useState<Settings>();
  const [form, setForm] = useState<Settings>({ server: '', name: '' });
  const [windowId, setWindowId] = useState<number>();
  const scriptsAllowed = userScriptsAllowed();

  useEffect(() => {
    // Known before the click: sidePanel.open must be called straight from the
    // click, without waiting on anything first.
    void chrome.windows.getCurrent().then((w) => setWindowId(w.id));
    // Attaches now if the worker is not attached yet, rather than at its next
    // retry, so the popup shows a fresh status.
    extension.reattach({}).catch(() => {});
    void loadSettings().then((s) => {
      setSaved(s);
      setForm(s);
    });
  }, []);

  const dirty = saved !== undefined && (form.server !== saved.server || form.name !== saved.name);
  // A URL with a path is fine: San Remote mounted under a prefix on an app's
  // own server is http://host:port/<prefix>.
  const server = normalizeServer(form.server);
  const save = async () => {
    if (server === undefined) return;
    const s = { server, name: form.name.trim() };
    await saveSettings(s);
    setSaved(s);
    setForm(s);
  };

  return (
    <Box w="360px" p="4">
      <Stack gap="4">
        <HStack justify="space-between">
          <Heading size="md">San Remote</Heading>
          <StatusBadge status={status} />
        </HStack>

        <StatusText status={status} />

        <Button
          size="sm"
          variant="outline"
          disabled={windowId === undefined}
          onClick={() => {
            void chrome.sidePanel.open({ windowId: windowId! }).then(() => window.close());
          }}
        >
          Open debug panel
        </Button>

        {!scriptsAllowed && (
          <Alert.Root status="warning">
            <Alert.Indicator />
            <Alert.Content>
              <Alert.Title>Allow User Scripts is off</Alert.Title>
              <Alert.Description>
                <Stack gap="2" align="start">
                  <Text>San Remote cannot run JavaScript until it is on, on the extension's details page.</Text>
                  <Button size="xs" onClick={() => void chrome.tabs.create({ url: extensionPage() })}>
                    Open the details page
                  </Button>
                </Stack>
              </Alert.Description>
            </Alert.Content>
          </Alert.Root>
        )}

        <Field.Root invalid={server === undefined}>
          <Field.Label>Server</Field.Label>
          <Input size="sm" value={form.server} onChange={(e) => setForm({ ...form, server: e.target.value })} />
          {server === undefined ? (
            <Field.ErrorText>An http or https URL, such as http://127.0.0.1:7476 or http://127.0.0.1:8080/san_remote.</Field.ErrorText>
          ) : (
            <Field.HelperText>Add the path when San Remote is mounted under one on another server.</Field.HelperText>
          )}
        </Field.Root>
        <Field.Root>
          <Field.Label>Browser name</Field.Label>
          <Input size="sm" value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} />
          <Field.HelperText>Picks this browser when several are attached.</Field.HelperText>
        </Field.Root>
        <Button size="sm" disabled={!dirty || server === undefined} onClick={() => void save()}>
          Save and reconnect
        </Button>
      </Stack>
    </Box>
  );
}

function StatusText({ status }: { status?: Status }) {
  if (!status || status.state === State.UNSPECIFIED) return <Text color="fg.muted">Starting…</Text>;
  const since = status.since ? timestampDate(status.since).toLocaleTimeString() : '';
  if (status.state === State.CONNECTED) {
    return (
      <Text color="fg.muted" fontSize="sm">
        Attached to {status.server} since {since}.
      </Text>
    );
  }
  if (status.state === State.CONNECTING) {
    return (
      <Text color="fg.muted" fontSize="sm">
        Connecting to {status.server}…
      </Text>
    );
  }
  return (
    <Stack gap="1">
      <Text fontSize="sm">
        Cannot reach {status.server}. Is <code>san_remote serve</code> running? Trying again every 30s.
      </Text>
      {status.error && (
        <Text color="fg.muted" fontSize="xs">
          {status.error}
        </Text>
      )}
    </Stack>
  );
}
