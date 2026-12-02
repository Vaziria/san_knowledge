import { Badge, ChakraProvider, defaultSystem } from '@chakra-ui/react';
import { type ReactNode, StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { State, type Status } from './gen/san/remote/extension/v1/extension_pb';

// mount renders a page (the popup, the side panel) in Chakra, following the
// system's light or dark mode: Chakra's dark styles key off the .dark class.
export function mount(page: ReactNode) {
  document.documentElement.classList.toggle('dark', matchMedia('(prefers-color-scheme: dark)').matches);
  createRoot(document.getElementById('root')!).render(
    <StrictMode>
      <ChakraProvider value={defaultSystem}>{page}</ChakraProvider>
    </StrictMode>,
  );
}

export function StatusBadge({ status }: { status?: Status }) {
  switch (status?.state) {
    case State.CONNECTED:
      return <Badge colorPalette="green">Connected</Badge>;
    case State.CONNECTING:
      return <Badge colorPalette="yellow">Connecting</Badge>;
    default:
      return <Badge colorPalette="red">Not connected</Badge>;
  }
}
