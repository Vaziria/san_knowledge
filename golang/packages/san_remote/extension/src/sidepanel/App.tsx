import { type Timestamp, timestampMs } from '@bufbuild/protobuf/wkt';
import { Badge, Box, Button, HStack, Heading, Stack, Text } from '@chakra-ui/react';
import { extension, useLog, useStatus } from '../client';
import { EntryState, type LogEntry, Path, State, type Status } from '../gen/san/remote/extension/v1/extension_pb';
import { StatusBadge } from '../ui';

// The debug panel: every command the hub sent and every call a website made,
// newest first, with its reply, live as they arrive (ExtensionService).
export function App() {
  const status = useStatus();
  const log = useLog();

  return (
    <Stack gap="3" p="3">
      <HStack justify="space-between">
        <Heading size="sm">San Remote commands</Heading>
        <StatusBadge status={status} />
      </HStack>
      <HStack justify="space-between" gap="2">
        <Text fontSize="xs" color="fg.muted">
          {statusLine(status)}
        </Text>
        <Button size="xs" variant="outline" disabled={log.length === 0} onClick={() => void extension.clearLog({})}>
          Clear
        </Button>
      </HStack>
      {log.length === 0 && (
        <Text fontSize="sm" color="fg.muted">
          No commands yet. They appear here as the hub or a website sends them.
        </Text>
      )}
      {[...log].reverse().map((e) => (
        <Entry key={e.id} entry={e} />
      ))}
    </Stack>
  );
}

function statusLine(s?: Status): string {
  if (!s) return '';
  if (s.state === State.CONNECTED) return `${s.server} · last ping ${s.lastPing ? time(s.lastPing) : 'none yet'}`;
  return s.error ? `${s.server} · ${s.error}` : s.server;
}

const states = {
  [EntryState.UNSPECIFIED]: ['running', 'yellow'],
  [EntryState.RUNNING]: ['running', 'yellow'],
  [EntryState.OK]: ['ok', 'green'],
  [EntryState.ERROR]: ['error', 'red'],
};

function Entry({ entry: e }: { entry: LogEntry }) {
  const [state, color] = states[e.state];
  const website = e.path === Path.WEBSITE;
  return (
    <Box borderWidth="1px" borderRadius="md" p="2">
      <Stack gap="1.5">
        <HStack gap="2" fontSize="xs">
          <Badge colorPalette="blue">{e.kind}</Badge>
          <Badge colorPalette={color}>
            {state}
            {e.durationMs !== undefined && ` · ${e.durationMs} ms`}
          </Badge>
          <Badge colorPalette={website ? 'purple' : 'gray'} title={website ? 'called by a website' : 'sent by san_remote serve'}>
            {website ? 'website' : 'hub'}
          </Badge>
          <Text color="fg.muted" ml="auto">
            {time(e.at)}
          </Text>
        </HStack>
        {website && (
          <Text fontSize="xs" color="fg.muted" truncate title={e.origin}>
            from {e.origin}
          </Text>
        )}
        {e.summary && (
          <Text fontSize="xs" truncate title={e.summary}>
            {e.summary}
          </Text>
        )}
        {e.request && <Block label={e.kind === 'exec' ? 'code' : 'request'} text={e.request} />}
        {e.reply !== undefined && (
          <Block label={state === 'error' ? 'error' : e.kind === 'exec' ? 'result' : 'reply'} text={e.reply} error={state === 'error'} />
        )}
      </Stack>
    </Box>
  );
}

function Block({ label, text, error }: { label: string; text: string; error?: boolean }) {
  return (
    <Box>
      <Text fontSize="2xs" color="fg.muted" textTransform="uppercase">
        {label}
      </Text>
      <Box
        as="pre"
        fontSize="xs"
        fontFamily="mono"
        whiteSpace="pre-wrap"
        wordBreak="break-word"
        maxH="200px"
        overflow="auto"
        bg="bg.muted"
        color={error ? 'fg.error' : undefined}
        p="2"
        borderRadius="sm"
      >
        {text}
      </Box>
    </Box>
  );
}

function time(t?: Timestamp): string {
  return t ? new Date(timestampMs(t)).toLocaleTimeString() : '';
}
