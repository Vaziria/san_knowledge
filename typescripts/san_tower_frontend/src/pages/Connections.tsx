import { timestampDate } from '@bufbuild/protobuf/wkt';
import {
  Badge,
  Button,
  Checkbox,
  HStack,
  Heading,
  IconButton,
  Image,
  Input,
  Menu,
  NativeSelect,
  Portal,
  Stack,
  Table,
  Tabs,
  Text,
  Textarea,
} from '@chakra-ui/react';
import { EllipsisVerticalIcon, PencilIcon, PlugZapIcon, Trash2Icon } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useSearchParams } from 'react-router';
import { connections, errorText, storages } from '../api';
import type { Connection, ConnectionSettings, TestConnectionResponse } from '../gen/san/tower/v1/connection_pb';
import type { Storage } from '../gen/san/tower/v1/storage_pb';
import { FormDialog, FormField, toast } from '../ui';
import { forgetConnections } from '../workflow/catalog';

// typeLabels names each connection type, by ConnectionSettings' field, in
// the order of the page's tabs.
const typeLabels: Record<string, string> = {
  sanRemote: 'San Remote',
  telegramBot: 'Telegram Bot',
  whatsapp: 'WhatsApp',
  binance: 'Binance',
  exness: 'Exness',
  github: 'GitHub',
  ssh: 'SSH',
  moviemov: 'MovieMov',
};
type ConnectionType = 'sanRemote' | 'telegramBot' | 'whatsapp' | 'binance' | 'exness' | 'github' | 'ssh' | 'moviemov';

// typeHelp says what a connection of each type is, over its tab's list.
const typeHelp: Record<ConnectionType, string> = {
  sanRemote:
    '`san_remote_apps api`, which posts to Threads, X, Facebook, Vidara and the other sites, and asks ChatGPT, Gemini, Grok and Claude, through your browser.',
  telegramBot: 'A bot from @BotFather, which the tower reads and sends Telegram messages as.',
  whatsapp: 'Your WhatsApp account, linked by scanning a QR code as WhatsApp Web is.',
  binance: 'A Binance futures account, through an API key, which the Finance steps read and trade on.',
  exness:
    'An Exness trading account, through the Exness Trader API, which the Exness steps read, and trade on with real money once Allow Trading is ticked.',
  github: 'A GitHub account, through a personal access token, which GitHub Create Issue uses.',
  ssh: 'An account on a server, through SSH: an SSH Session opens a shell there, which SSH Exec steps run commands in.',
  moviemov:
    'An admin login on a site made from web_movie (MovieMov, moviemov.id), where the MovieMov steps upload, change, list and delete movies and read broken-video reports.',
};

// binanceNetworks are a Binance connection's networks; Live trades real money.
const binanceNetworks: Record<string, string> = {
  testnet: 'Testnet (testnet.binancefuture.com)',
  demo: 'Demo Trading (demo-fapi.binance.com)',
  live: 'Live (fapi.binance.com): real money',
};

// address is what a connection points at, for the list: a bot by its id,
// the part of its token before the colon, which is not secret; a WhatsApp
// account by its number; a Binance account by its network and the start of
// its API key; an Exness account by its number and whether steps may trade
// on it; a GitHub token by its kind only, since all of it is secret;
// a server by user@host:port; a MovieMov site by its admin and API.
const address = (s?: ConnectionSettings) => {
  switch (s?.type.case) {
    case 'sanRemote':
      return s.type.value.browser ? `${s.type.value.url} · ${s.type.value.browser}` : s.type.value.url;
    case 'telegramBot': {
      const n = s.type.value.allowedUsers.length;
      return `bot ${s.type.value.token.split(':')[0]}${n ? ` · ${n} allowed user${n === 1 ? '' : 's'}` : ''}`;
    }
    case 'whatsapp':
      return `+${s.type.value.phone}`;
    case 'binance':
      return `${s.type.value.network || 'testnet'} · key ${s.type.value.apiKey.slice(0, 6)}…`;
    case 'exness':
      return `account ${s.type.value.accountId} · ${s.type.value.allowTrading ? 'trading allowed' : 'read only'}`;
    case 'github':
      return s.type.value.token.startsWith('github_pat_') ? 'fine-grained token' : 'classic token';
    case 'ssh':
      return `${s.type.value.user}@${s.type.value.host}:${s.type.value.port || 22}`;
    case 'moviemov':
      return `${s.type.value.username} · ${s.type.value.baseUri}`;
  }
  return '';
};

// pngURL is a PNG's bytes as a data URL, for an <img>.
const pngURL = (png: Uint8Array) => {
  let s = '';
  for (const b of png) s += String.fromCharCode(b);
  return `data:image/png;base64,${btoa(s)}`;
};

// Connections lists the tower's connections to other programs
// (ConnectionService), which workflow steps use, and creates, edits, tests
// and deletes them. The types are San Remote, `san_remote_apps api`, which posts
// through the user's own browser, Telegram Bot, a bot from @BotFather,
// WhatsApp, Binance, a futures account through an API key, and GitHub, an
// account through a personal access token. A tab per
// type (the user, 2026-10-28), after All, lists that type's connections, and
// its New connection makes one of it; the tab is in the URL (?type=binance).
export function Connections() {
  const [params, setParams] = useSearchParams();
  const tab = (Object.keys(typeLabels) as ConnectionType[]).find((t) => t === params.get('type')) ?? 'all';
  const [list, setList] = useState<Connection[]>();
  const [error, setError] = useState('');
  const [reload, setReload] = useState(0);
  const [editing, setEditing] = useState<Connection | 'new'>();
  const [deleting, setDeleting] = useState<Connection>();

  useEffect(() => {
    connections.listConnections({}).then(
      (r) => {
        setList(r.connections);
        setError('');
      },
      (err: unknown) => setError(errorText(err)),
    );
  }, [reload]);
  const changed = () => {
    forgetConnections();
    setReload((n) => n + 1);
  };

  const test = async (c: Connection) => {
    try {
      // The id fills in what the tower does not send back (a MovieMov password,
      // an Exness private key).
      const r = await connections.testConnection({ settings: c.settings, id: c.id });
      toast(`${c.name}: ${r.message}`, !r.ok);
    } catch (err) {
      toast(`${c.name}: ${errorText(err)}`, true);
    }
  };

  const count = (t: ConnectionType) => list?.filter((c) => c.settings?.type.case === t).length ?? 0;
  const shown = tab === 'all' ? list : list?.filter((c) => c.settings?.type.case === tab);

  return (
    <Stack gap="4">
      <HStack justify="space-between">
        <Heading size="lg">Connections</Heading>
        <Button size="sm" colorPalette="blue" onClick={() => setEditing('new')}>
          New {tab === 'all' ? 'connection' : `${typeLabels[tab]} connection`}
        </Button>
      </HStack>
      <Tabs.Root value={tab} onValueChange={(e) => setParams(e.value === 'all' ? {} : { type: e.value })}>
        <Tabs.List flexWrap="wrap">
          <Tabs.Trigger value="all">
            All <Badge size="sm">{list?.length ?? 0}</Badge>
          </Tabs.Trigger>
          {(Object.keys(typeLabels) as ConnectionType[]).map((t) => (
            <Tabs.Trigger key={t} value={t}>
              {typeLabels[t]} <Badge size="sm">{count(t)}</Badge>
            </Tabs.Trigger>
          ))}
        </Tabs.List>
      </Tabs.Root>
      <Text color="fg.muted" textStyle="sm">
        {tab === 'all'
          ? 'Programs the workflow steps use. ' +
            (Object.keys(typeLabels) as ConnectionType[]).map((t) => `${typeLabels[t]}: ${typeHelp[t]}`).join(' ')
          : typeHelp[tab]}
      </Text>
      {error ? (
        <Text color="fg.error">The tower does not answer: {error}</Text>
      ) : !shown ? (
        <Text color="fg.muted">Loading...</Text>
      ) : shown.length === 0 ? (
        <Text color="fg.muted">No {tab === 'all' ? '' : `${typeLabels[tab]} `}connections yet.</Text>
      ) : (
        <Table.ScrollArea borderWidth="1px" rounded="md">
          <Table.Root size="sm" interactive>
            <Table.Header>
              <Table.Row>
                <Table.ColumnHeader>Name</Table.ColumnHeader>
                {tab === 'all' && <Table.ColumnHeader>Type</Table.ColumnHeader>}
                <Table.ColumnHeader>Address</Table.ColumnHeader>
                <Table.ColumnHeader>Last change</Table.ColumnHeader>
                <Table.ColumnHeader w="12" />
              </Table.Row>
            </Table.Header>
            <Table.Body>
              {shown.map((c) => (
                <Table.Row key={c.id} cursor="pointer" onClick={() => setEditing(c)}>
                  <Table.Cell fontWeight="semibold">{c.name}</Table.Cell>
                  {tab === 'all' && <Table.Cell>{typeLabels[c.settings?.type.case ?? ''] ?? 'Unknown'}</Table.Cell>}
                  <Table.Cell fontFamily="mono">{address(c.settings)}</Table.Cell>
                  <Table.Cell color="fg.muted">{c.updatedAt && timestampDate(c.updatedAt).toLocaleString()}</Table.Cell>
                  {/* The menu is the row's own: a click in it does not open the editor. */}
                  <Table.Cell textAlign="end" py="0" onClick={(e) => e.stopPropagation()}>
                    <RowMenu
                      name={c.name}
                      onEdit={() => setEditing(c)}
                      onTest={() => void test(c)}
                      onDelete={() => setDeleting(c)}
                    />
                  </Table.Cell>
                </Table.Row>
              ))}
            </Table.Body>
          </Table.Root>
        </Table.ScrollArea>
      )}
      {editing && (
        <ConnectionDialog
          connection={editing === 'new' ? undefined : editing}
          type={tab === 'all' ? undefined : tab}
          onClose={() => setEditing(undefined)}
          onSaved={changed}
        />
      )}
      {deleting && (
        <FormDialog
          title={`Delete connection ${deleting.name}?`}
          submitText="Delete"
          danger
          onClose={() => setDeleting(undefined)}
          onSubmit={async () => {
            await connections.deleteConnection({ id: deleting.id });
            toast(`Deleted connection ${deleting.name}`);
            changed();
          }}
        >
          <Text>Workflow steps that use it fail from then on, until you pick another connection in them.</Text>
        </FormDialog>
      )}
    </Stack>
  );
}

function RowMenu({
  name,
  onEdit,
  onTest,
  onDelete,
}: {
  name: string;
  onEdit: () => void;
  onTest: () => void;
  onDelete: () => void;
}) {
  return (
    <Menu.Root
      positioning={{ placement: 'bottom-end' }}
      onSelect={(e) => (({ edit: onEdit, test: onTest, delete: onDelete }) as Record<string, () => void>)[e.value]?.()}
    >
      <Menu.Trigger asChild>
        <IconButton aria-label={`Actions for ${name}`} title="Actions" size="xs" variant="ghost" color="fg.muted">
          <EllipsisVerticalIcon />
        </IconButton>
      </Menu.Trigger>
      <Portal>
        <Menu.Positioner>
          <Menu.Content minW="36">
            <Menu.Item value="edit">
              <PencilIcon />
              Edit
            </Menu.Item>
            <Menu.Item value="test">
              <PlugZapIcon />
              Test
            </Menu.Item>
            <Menu.Separator />
            <Menu.Item value="delete" color="fg.error" _hover={{ bg: 'bg.error', color: 'fg.error' }}>
              <Trash2Icon />
              Delete
            </Menu.Item>
          </Menu.Content>
        </Menu.Positioner>
      </Portal>
    </Menu.Root>
  );
}

// ConnectionDialog creates a connection, of type when given (the tab's), or
// edits one, and tests what is typed in before it is saved. A new WhatsApp
// connection is made by linking (PairWhatsApp): the dialog shows the QR codes
// to scan, and the connection exists once the phone is linked and connected;
// closing it stops that.
function ConnectionDialog({
  connection,
  type: initialType,
  onClose,
  onSaved,
}: {
  connection?: Connection;
  type?: ConnectionType;
  onClose: () => void;
  onSaved: () => void;
}) {
  const old = connection?.settings?.type;
  const [type, setType] = useState<ConnectionType>(old?.case ?? initialType ?? 'sanRemote');
  const [name, setName] = useState(connection?.name ?? '');
  const [url, setUrl] = useState(old?.case === 'sanRemote' ? old.value.url : 'http://127.0.0.1:7478');
  // The browser its steps drive, by id or name; empty for the only one.
  const [browser, setBrowser] = useState(old?.case === 'sanRemote' ? old.value.browser : '');
  const [token, setToken] = useState(old?.case === 'telegramBot' ? old.value.token : '');
  // A bot's Allowed Users, as typed: Telegram ids separated by commas,
  // spaces or lines.
  const [allowed, setAllowed] = useState(old?.case === 'telegramBot' ? old.value.allowedUsers.join(', ') : '');
  const allowedIds = allowed
    .split(/[\s,]+/)
    .filter(Boolean)
    .map((s) => (/^\d+$/.test(s) ? BigInt(s) : BigInt(-1)));
  const [apiKey, setApiKey] = useState(old?.case === 'binance' ? old.value.apiKey : '');
  const [apiSecret, setApiSecret] = useState(old?.case === 'binance' ? old.value.apiSecret : '');
  const [network, setNetwork] = useState(old?.case === 'binance' ? old.value.network || 'testnet' : 'testnet');
  const [githubToken, setGithubToken] = useState(old?.case === 'github' ? old.value.token : '');
  // An Exness account. Like a MovieMov password, the tower never sends the
  // private key back: empty keeps the saved one (privateKeySet).
  const [exness, setExness] = useState(() => {
    const e = old?.case === 'exness' ? old.value : undefined;
    return {
      apiKey: e?.apiKey ?? '',
      privateKey: '',
      accountId: e?.accountId ?? '',
      gateway: e?.gateway ?? '',
      accessPoint: e?.accessPoint ?? '',
      allowTrading: e?.allowTrading ?? false,
    };
  });
  const privateKeySet = old?.case === 'exness' && old.value.privateKeySet;
  const exnessInput = (field: 'apiKey' | 'privateKey' | 'accountId' | 'gateway' | 'accessPoint') => ({
    value: exness[field],
    onChange: (e: { currentTarget: { value: string } }) => {
      const value = e.currentTarget.value;
      setExness((x) => ({ ...x, [field]: value }));
    },
  });
  // A MovieMov login. The tower never sends the password back: empty keeps
  // the saved one (passwordSet), a typed one replaces it.
  const [movieMov, setMovieMov] = useState(() => ({
    baseUri: old?.case === 'moviemov' ? old.value.baseUri : 'https://moviemov.id/api',
    username: old?.case === 'moviemov' ? old.value.username : '',
    password: '',
  }));
  const passwordSet = old?.case === 'moviemov' && old.value.passwordSet;
  const movieMovInput = (field: keyof typeof movieMov) => ({
    value: movieMov[field],
    onChange: (e: { currentTarget: { value: string } }) => {
      const value = e.currentTarget.value;
      setMovieMov((m) => ({ ...m, [field]: value }));
    },
  });
  // An SSH connection's fields, as typed; its port as text, empty for 22.
  const [ssh, setSsh] = useState(() => {
    const s = old?.case === 'ssh' ? old.value : undefined;
    return {
      host: s?.host ?? '',
      port: s?.port && s.port !== 22 ? String(s.port) : '',
      user: s?.user ?? '',
      password: s?.password ?? '',
      privateKey: s?.privateKey ?? '',
      passphrase: s?.passphrase ?? '',
      hostKey: s?.hostKey ?? '',
    };
  });
  const sshInput = (field: keyof typeof ssh) => ({
    value: ssh[field],
    onChange: (e: { currentTarget: { value: string } }) => {
      const value = e.currentTarget.value;
      setSsh((s) => ({ ...s, [field]: value }));
    },
  });
  const [result, setResult] = useState<TestConnectionResponse>();
  const [testing, setTesting] = useState(false);
  const [qr, setQr] = useState<string>(); // the QR code to scan, as a data URL
  const [asking, setAsking] = useState(false); // linking, before the first code
  const abort = useRef<AbortController>(undefined);
  const linking = type === 'whatsapp' && !connection;
  // The storages, for a WhatsApp connection's database: required.
  const [storageList, setStorageList] = useState<Storage[]>();
  const [storageId, setStorageId] = useState(0);
  useEffect(() => {
    if (type !== 'whatsapp' || storageList) return;
    storages.listStorages({}).then(
      (r) => setStorageList(r.storages),
      () => setStorageList([]),
    );
  }, [type, storageList]);
  const settings =
    type === 'sanRemote'
      ? { type: { case: 'sanRemote' as const, value: { url: url.trim(), browser: browser.trim() } } }
      : type === 'telegramBot'
        ? { type: { case: 'telegramBot' as const, value: { token: token.trim(), allowedUsers: allowedIds } } }
        : type === 'binance'
          ? { type: { case: 'binance' as const, value: { apiKey: apiKey.trim(), apiSecret: apiSecret.trim(), network } } }
          : type === 'exness'
            ? {
                type: {
                  case: 'exness' as const,
                  value: {
                    apiKey: exness.apiKey.trim(),
                    privateKey: exness.privateKey.trim(),
                    accountId: exness.accountId.trim(),
                    gateway: exness.gateway.trim(),
                    accessPoint: exness.accessPoint.trim(),
                    allowTrading: exness.allowTrading,
                  },
                },
              }
          : type === 'github'
            ? { type: { case: 'github' as const, value: { token: githubToken.trim() } } }
            : type === 'ssh'
              ? {
                  type: {
                    case: 'ssh' as const,
                    value: {
                      host: ssh.host.trim(),
                      port: Number(ssh.port.trim()) || 0,
                      user: ssh.user.trim(),
                      password: ssh.password,
                      privateKey: ssh.privateKey.trim(),
                      passphrase: ssh.passphrase,
                      hostKey: ssh.hostKey.trim(),
                    },
                  },
                }
              : type === 'moviemov'
                ? {
                    type: {
                      case: 'moviemov' as const,
                      value: {
                        baseUri: movieMov.baseUri.trim(),
                        username: movieMov.username.trim(),
                        password: movieMov.password,
                      },
                    },
                  }
                : { type: { case: 'whatsapp' as const, value: old?.case === 'whatsapp' ? old.value : { jid: '' } } };
  const close = () => {
    abort.current?.abort();
    onClose();
  };

  // link links a WhatsApp account: it shows each QR code until the phone
  // has scanned one and the tower made the connection.
  const link = async () => {
    if (!storageId) throw new Error("Pick a storage: its folder keeps the device's database");
    const ac = new AbortController();
    abort.current = ac;
    setAsking(true);
    try {
      for await (const r of connections.pairWhatsApp({ name: name.trim(), storageId }, { signal: ac.signal })) {
        if (r.connection) {
          const wa = r.connection.settings?.type;
          toast(`Linked ${wa?.case === 'whatsapp' ? `+${wa.value.phone}` : 'WhatsApp'} as ${r.connection.name}`);
          onSaved();
          return;
        }
        if (r.qrPng.length) {
          setQr(pngURL(r.qrPng));
          setAsking(false);
        }
      }
      throw new Error('WhatsApp ended the linking before a phone scanned the code');
    } finally {
      setQr(undefined);
      setAsking(false);
    }
  };

  const test = async () => {
    setTesting(true);
    try {
      setResult(await connections.testConnection({ settings, id: connection?.id ?? 0 }));
    } catch (err) {
      setResult({ ok: false, message: errorText(err) } as TestConnectionResponse);
    }
    setTesting(false);
  };

  return (
    <FormDialog
      title={connection ? `Edit connection ${connection.name}` : 'New connection'}
      submitText={linking ? 'Link with QR code' : connection ? 'Save' : 'Create'}
      onClose={close}
      onSubmit={async () => {
        if (linking) return link();
        const c = { id: connection?.id ?? 0, name: name.trim(), settings };
        if (connection) await connections.updateConnection({ connection: c });
        else await connections.createConnection({ connection: c });
        toast(`${connection ? 'Saved' : 'Created'} connection ${c.name}`);
        onSaved();
      }}
    >
      {/* A connection keeps its type: the steps that use it are of that type. */}
      <FormField label="Type">
        <NativeSelect.Root disabled={!!connection}>
          <NativeSelect.Field
            value={type}
            onChange={(e) => {
              setType(e.currentTarget.value as ConnectionType);
              setResult(undefined);
            }}
          >
            {Object.entries(typeLabels).map(([value, label]) => (
              <option key={value} value={value}>
                {label}
              </option>
            ))}
          </NativeSelect.Field>
          <NativeSelect.Indicator />
        </NativeSelect.Root>
      </FormField>
      <FormField label="Name" help="Unique; steps show it when you pick a connection.">
        <Input
          autoFocus
          value={name}
          onChange={(e) => setName(e.currentTarget.value)}
          placeholder={({ sanRemote: 'My Chrome', telegramBot: 'My bot', whatsapp: 'My WhatsApp', binance: 'Binance testnet', exness: 'My Exness', github: 'My GitHub', ssh: 'My server', moviemov: 'MovieMov' } as Record<ConnectionType, string>)[type]}
        />
      </FormField>
      {type === 'whatsapp' ? (
        old?.case === 'whatsapp' ? (
          <>
            <FormField label="Account" help="To link another account, make a new connection.">
              <Text fontFamily="mono">
                +{old.value.phone} {old.value.name && `(${old.value.name})`}
              </Text>
            </FormField>
            <FormField
              label="Database"
              help="The device's keys, in this storage's folder; named by the hash of the connection's name as it was made, so a rename keeps it."
            >
              <Text>
                {storageList?.find((s) => s.id === old.value.storageId)?.name ?? `storage ${old.value.storageId}`}
              </Text>
              <Text fontFamily="mono" textStyle="xs" color="fg.muted" wordBreak="break-all">
                {old.value.database}
              </Text>
            </FormField>
          </>
        ) : qr ? (
          <Stack align="center" gap="2">
            <Image src={qr} alt="QR code to scan with WhatsApp" w="64" h="64" rounded="md" />
            <Text textStyle="sm" color="fg.muted" textAlign="center">
              On your phone: WhatsApp › Settings › Linked devices › Link a device, then scan this code. A new code
              comes every 20 seconds or so.
            </Text>
          </Stack>
        ) : asking ? (
          <Text textStyle="sm" color="fg.muted">
            Asking WhatsApp for a code...
          </Text>
        ) : (
          <>
            <FormField
              label="Storage"
              help="Required: its folder keeps the device's database, a file named by the hash of the connection's name. Storages are registered on the Storage page."
            >
              {storageList?.length === 0 ? (
                <Text textStyle="sm" color="fg.error">
                  No storage yet: register one on the Storage page first.
                </Text>
              ) : (
                <NativeSelect.Root>
                  <NativeSelect.Field value={storageId} onChange={(e) => setStorageId(Number(e.currentTarget.value))}>
                    <option value={0}>Pick a storage...</option>
                    {storageList?.map((s) => (
                      <option key={s.id} value={s.id}>
                        {s.name} ({s.absolutePath})
                      </option>
                    ))}
                  </NativeSelect.Field>
                  <NativeSelect.Indicator />
                </NativeSelect.Root>
              )}
            </FormField>
            <Text textStyle="sm" color="fg.muted">
              Links this tower to your WhatsApp account as a linked device, as WhatsApp Web is: Link shows a QR code to
              scan with your phone, and the connection is made once the phone is linked. WhatsApp does not allow
              unofficial programs and may ban an account that uses one: use a number you can risk.
            </Text>
          </>
        )
      ) : type === 'binance' ? (
        <>
          <FormField
            label="Network"
            help="Testnet and Demo Trading are play money: make the API key there. Live trades real money with a key from your Binance account."
          >
            <NativeSelect.Root>
              <NativeSelect.Field value={network} onChange={(e) => setNetwork(e.currentTarget.value)}>
                {Object.entries(binanceNetworks).map(([value, label]) => (
                  <option key={value} value={value}>
                    {label}
                  </option>
                ))}
              </NativeSelect.Field>
              <NativeSelect.Indicator />
            </NativeSelect.Root>
          </FormField>
          <FormField label="API key" help="USD-M futures. Test reads the wallet with it; nothing is traded.">
            <Input fontFamily="mono" value={apiKey} onChange={(e) => setApiKey(e.currentTarget.value)} />
          </FormField>
          <FormField label="API secret" help="It stays in the tower: an export leaves connection settings behind.">
            <Input
              type="password"
              fontFamily="mono"
              value={apiSecret}
              onChange={(e) => setApiSecret(e.currentTarget.value)}
            />
          </FormField>
        </>
      ) : type === 'exness' ? (
        <>
          <Text textStyle="sm" color="fg.muted">
            Exness has no test network: every order is real money. Make the key in Exness's Personal Area › Key
            Management (a fully verified Exness trading account; standard MetaTrader accounts cannot connect).
          </Text>
          <FormField label="API key" help="The key's identifier from Key Management (exnsk-…).">
            <Input fontFamily="mono" placeholder="exnsk-…" {...exnessInput('apiKey')} />
          </FormField>
          <FormField
            label="Private key"
            help="Signs the requests: the 128 hexadecimal characters Key Management gave, or your own Ed25519 key as unencrypted PKCS#8 PEM. It stays in the tower: it is never shown again, and an export leaves connection settings behind."
          >
            <Textarea
              fontFamily="mono"
              textStyle="xs"
              rows={3}
              autoComplete="off"
              placeholder={privateKeySet ? 'Saved; paste a new one to change it' : ''}
              css={{ WebkitTextSecurity: exness.privateKey ? 'disc' : 'none' }}
              {...exnessInput('privateKey')}
            />
          </FormField>
          <FormField label="Account" help="The trading account's number, which the key may use.">
            <Input fontFamily="mono" inputMode="numeric" placeholder="123456" {...exnessInput('accountId')} />
          </FormField>
          <FormField
            label="Gateway"
            help="The host Key Management's DNS widget shows (https://…). The tower asks it once for the account's Access Point."
          >
            <Input fontFamily="mono" placeholder="https://…" {...exnessInput('gateway')} />
          </FormField>
          <FormField label="Access Point" help="Optional: the account's own address, to skip asking the Gateway.">
            <Input fontFamily="mono" placeholder="Asked from the Gateway" {...exnessInput('accessPoint')} />
          </FormField>
          <Checkbox.Root
            size="sm"
            checked={exness.allowTrading}
            onCheckedChange={(e) => setExness((x) => ({ ...x, allowTrading: e.checked === true }))}
          >
            <Checkbox.HiddenInput />
            <Checkbox.Control />
            <Checkbox.Label fontWeight="normal">
              Allow Trading: Exness Order, Close Position and Move Stop may trade real money. Off, they refuse and the
              connection only reads.
            </Checkbox.Label>
          </Checkbox.Root>
          <Text textStyle="xs" color="fg.muted">
            Test reads the account and its money; nothing is traded.
          </Text>
        </>
      ) : type === 'ssh' ? (
        <>
          <HStack gap="3" align="flex-start">
            <FormField label="Host" help="The server's name or address.">
              <Input fontFamily="mono" placeholder="192.168.1.5" {...sshInput('host')} />
            </FormField>
            <FormField label="Port">
              <Input fontFamily="mono" w="24" placeholder="22" inputMode="numeric" {...sshInput('port')} />
            </FormField>
          </HStack>
          <FormField label="User" help="The account to log in as.">
            <Input fontFamily="mono" placeholder="pi" {...sshInput('user')} />
          </FormField>
          <FormField
            label="Private key"
            help="The key's text, as its file has it (cat ~/.ssh/id_ed25519). It logs in when given; else the password does. It stays in the tower: an export leaves connection settings behind."
          >
            <Textarea
              fontFamily="mono"
              textStyle="xs"
              rows={4}
              placeholder="-----BEGIN OPENSSH PRIVATE KEY-----"
              css={{ WebkitTextSecurity: ssh.privateKey ? 'disc' : 'none' }}
              {...sshInput('privateKey')}
            />
          </FormField>
          {ssh.privateKey.trim() ? (
            <FormField label="Passphrase" help="Only when the key is locked with one.">
              <Input type="password" fontFamily="mono" {...sshInput('passphrase')} />
            </FormField>
          ) : (
            <FormField label="Password" help="The user's password on the server.">
              <Input type="password" fontFamily="mono" {...sshInput('password')} />
            </FormField>
          )}
          <FormField
            label="Host key"
            help="The server's key, kept the first time the tower connects; a server that gives another is refused from then on. Clear it when the server's key changed on purpose. A new host or port clears it."
          >
            <Input fontFamily="mono" textStyle="xs" placeholder="Kept on first connect" {...sshInput('hostKey')} />
          </FormField>
        </>
      ) : type === 'moviemov' ? (
        <>
          <FormField
            label="Base URI"
            help="The site's API: https://moviemov.id/api, or that of any site made from web_movie (a site's address alone gets /api)."
          >
            <Input fontFamily="mono" placeholder="https://moviemov.id/api" {...movieMovInput('baseUri')} />
          </FormField>
          <FormField label="Username" help="The admin's email, as in the site's admin login. Only admins can log in.">
            <Input fontFamily="mono" placeholder="admin@moviemov.id" {...movieMovInput('username')} />
          </FormField>
          <FormField
            label="Password"
            help="The tower logs in itself, keeps the token in memory and logs in again only when the site refuses it (the site allows 5 logins a minute). The password stays in the tower: it is never shown again, and an export leaves connection settings behind. Test logs in and asks the site who it is; nothing is changed."
          >
            <Input
              type="password"
              fontFamily="mono"
              autoComplete="new-password"
              placeholder={passwordSet ? 'Saved; type a new one to change it' : ''}
              {...movieMovInput('password')}
            />
          </FormField>
        </>
      ) : type === 'github' ? (
        <FormField
          label="Token"
          help="A personal access token: GitHub › Settings › Developer settings › Personal access tokens. A fine-grained one (github_pat_…) can be kept to some repositories and permissions; a classic one (ghp_…) has scopes. Test asks GitHub whose token it is; nothing is changed. It stays in the tower: an export leaves connection settings behind."
        >
          <Input
            type="password"
            fontFamily="mono"
            value={githubToken}
            onChange={(e) => setGithubToken(e.currentTarget.value)}
            placeholder="github_pat_…"
          />
        </FormField>
      ) : type === 'sanRemote' ? (
        <>
          <FormField
            label="URL"
            help="Where `san_remote_apps api` listens. Start it with `san_remote_apps api` (it needs `san_remote serve`)."
          >
            <Input fontFamily="mono" value={url} onChange={(e) => setUrl(e.currentTarget.value)} />
          </FormField>
          <FormField
            label="Browser"
            help="The browser this connection's steps drive: its name in the San Remote popup, or its id. Empty takes the only one attached. Each Chrome profile is its own browser with its own sign-ins, so make a connection per profile. Test lists the attached ones."
          >
            <Input
              fontFamily="mono"
              value={browser}
              onChange={(e) => setBrowser(e.currentTarget.value)}
              placeholder="the only one attached"
              list="san-remote-browsers"
            />
            <datalist id="san-remote-browsers">
              {result?.browsers.map((b) => <option key={b} value={b} />)}
            </datalist>
          </FormField>
        </>
      ) : (
        <>
          <FormField
            label="Token"
            help="From @BotFather in Telegram: /newbot makes a bot and gives its token. In a group the bot sees every message only with its privacy mode off (/setprivacy)."
          >
            <Input
              type="password"
              fontFamily="mono"
              value={token}
              onChange={(e) => setToken(e.currentTarget.value)}
              placeholder="123456:ABC-DEF1234"
            />
          </FormField>
          <FormField
            label="Allowed Users"
            help={
              "Telegram user ids, separated by commas, who may use the bot's commands, menus and forms, in every workflow of this bot; their messages alone start Telegram Message triggers too. Anyone else is told 'Maaf, tidak punya akses (ID kamu: …)': send the bot a command and copy your id from its answer. Empty: Telegram Message triggers take every message, as before, and Telegram Command, Menu and Form refuse to run."
            }
          >
            <Input fontFamily="mono" value={allowed} onChange={(e) => setAllowed(e.currentTarget.value)} placeholder="123456789, 987654321" />
          </FormField>
        </>
      )}
      {!linking && (
        <HStack gap="3" align="flex-start">
          <Button type="button" size="sm" variant="outline" loading={testing} onClick={() => void test()}>
            <PlugZapIcon />
            Test
          </Button>
          {result && (
            <Text textStyle="sm" color={result.ok ? 'fg.success' : 'fg.error'} pt="1.5">
              {result.message}
            </Text>
          )}
        </HStack>
      )}
    </FormDialog>
  );
}
