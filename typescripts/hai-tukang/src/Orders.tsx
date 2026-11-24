import { Badge, Box, Button, Checkbox, Flex, Heading, Stack, Text } from '@chakra-ui/react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { TFunction } from 'i18next'
import { errorCode, orderClient, pushEvent } from './api'
import { ErrorAlert, useFormatDate, WhatsAppButton } from './components'
import { Handover, OrderParty, OrderStatus, type Order } from './gen/haitukang/v1/order_pb'
import type { ErrorCode } from './i18n/id'
import { useFormatRupiah } from './money'

export type Viewer = 'buyer' | 'store'

const open = new Set([OrderStatus.PLACED, OrderStatus.CHANGED, OrderStatus.ACCEPTED, OrderStatus.READY, OrderStatus.HANDED_OVER])

// statusName is the order's state as its viewer reads it.
export function statusName(t: TFunction, o: Order, viewer: Viewer) {
  const pickup = o.handover === Handover.PICKUP
  switch (o.status) {
    case OrderStatus.PLACED:
      return viewer === 'store' ? t('orders.status.placedStore') : t('orders.status.placed')
    case OrderStatus.CHANGED:
      return viewer === 'store' ? t('orders.status.changedStore') : t('orders.status.changed')
    case OrderStatus.ACCEPTED:
      return viewer === 'store' ? t('orders.status.acceptedStore') : t('orders.status.accepted')
    case OrderStatus.READY:
      return pickup ? t('orders.status.readyPickup') : t('orders.status.readyDelivery')
    case OrderStatus.HANDED_OVER:
      return pickup ? t('orders.status.handedPickup') : t('orders.status.handedDelivery')
    case OrderStatus.RECEIVED:
      return t('orders.status.received')
    case OrderStatus.REJECTED:
      return t('orders.status.rejected')
    case OrderStatus.CANCELLED:
      return o.cancelledBy === OrderParty.STORE ? t('orders.status.cancelledStore') : t('orders.status.cancelledBuyer')
    case OrderStatus.EXPIRED:
      return t('orders.status.expired')
  }
  return ''
}

// needsMe: the viewer is the one who has to act.
const needsMe = (o: Order, viewer: Viewer) =>
  viewer === 'store'
    ? o.status === OrderStatus.PLACED || o.status === OrderStatus.ACCEPTED || o.status === OrderStatus.READY
    : o.status === OrderStatus.CHANGED || o.status === OrderStatus.READY || o.status === OrderStatus.HANDED_OVER

function StatusBadge({ order, viewer }: { order: Order; viewer: Viewer }) {
  const { t } = useTranslation()
  // The viewer's turn stands out; a wait is outlined; an end is plain.
  const mine = needsMe(order, viewer)
  const palette = !open.has(order.status) ? (order.status === OrderStatus.RECEIVED ? 'green' : 'gray') : mine ? 'orange' : 'ochre'
  const variant = mine ? 'solid' : open.has(order.status) ? 'outline' : 'subtle'
  return (
    <Badge colorPalette={palette} variant={variant} size="md" whiteSpace="normal" data-testid="order-status">
      {statusName(t, order, viewer)}
    </Badge>
  )
}

// useOrders loads the viewer's orders, again on a push.
export function useOrders(viewer: Viewer) {
  const [list, setList] = useState<Order[] | null>(null)
  const [error, setError] = useState<ErrorCode | null>(null)
  const load = useCallback(async () => {
    try {
      const res = viewer === 'store' ? await orderClient.listStoreOrders({}) : await orderClient.listMyOrders({})
      setList(res.orders)
      setError(null)
    } catch (err) {
      setError(errorCode(err))
    }
  }, [viewer])
  useEffect(() => void load(), [load])
  useEffect(() => {
    const reload = () => void load()
    window.addEventListener(pushEvent, reload)
    return () => window.removeEventListener(pushEvent, reload)
  }, [load])
  return { list, error, load }
}

// OrderList is the viewer's orders; one opens in place.
export function OrderList({ viewer, openId, onOpen }: { viewer: Viewer; openId?: bigint | null; onOpen?: (id: bigint | null) => void }) {
  const { t } = useTranslation()
  const formatDate = useFormatDate()
  const rupiah = useFormatRupiah()
  const { list, error, load } = useOrders(viewer)
  const [own, setOwn] = useState<bigint | null>(null)
  const shown = openId !== undefined ? openId : own
  const choose = onOpen ?? setOwn
  const order = shown ? list?.find((o) => o.id === shown) : undefined
  if (order) {
    return (
      <OrderDetail
        order={order}
        viewer={viewer}
        onBack={() => {
          choose(null)
          void load()
        }}
        onChange={() => void load()}
      />
    )
  }
  return (
    <Stack gap="3" data-testid={`orders-${viewer}`}>
      <ErrorAlert code={error} />
      {list && list.length === 0 && <Text color="ink.500">{viewer === 'store' ? t('orders.noneStore') : t('orders.none')}</Text>}
      {list?.map((o) => (
        <Box
          key={o.id.toString()}
          as="button"
          onClick={() => choose(o.id)}
          textAlign="start"
          w="full"
          bg="white"
          borderWidth="1px"
          borderColor={needsMe(o, viewer) ? 'orange.300' : 'ink.100'}
          rounded="xl"
          p="3"
          data-testid="order-card"
        >
          <Flex justify="space-between" align="flex-start" gap="2">
            <Stack gap="1" minW="0">
              <Text fontWeight="semibold">
                {o.code} · {viewer === 'store' ? o.buyerName : o.storeName}
              </Text>
              <Text fontSize="sm" color="ink.600">
                {t('orders.itemCount', { count: o.lines.length })} · {rupiah(o.total)}
              </Text>
              <Text fontSize="xs" color="ink.600">
                {t('orders.placedAt', { date: formatDate(o.createdAt) })}
              </Text>
            </Stack>
            <StatusBadge order={o} viewer={viewer} />
          </Flex>
        </Box>
      ))}
    </Stack>
  )
}

export function OrderDetail({ order, viewer, onBack, onChange }: { order: Order; viewer: Viewer; onBack: () => void; onChange: () => void }) {
  const { t } = useTranslation()
  const formatDate = useFormatDate()
  const rupiah = useFormatRupiah()
  const [current, setCurrent] = useState(order)
  const [soldOut, setSoldOut] = useState<bigint[]>([])
  const [pending, setPending] = useState<string | null>(null)
  const [error, setError] = useState<ErrorCode | null>(null)
  const [confirmCancel, setConfirmCancel] = useState(false)
  useEffect(() => setCurrent(order), [order])
  const o = current
  const pickup = o.handover === Handover.PICKUP
  // While the store ticks sold-out lines, the totals shown are the new ones.
  const gone = (id: bigint, soldOutNow: boolean) => soldOutNow || soldOut.includes(id)
  const subtotal = o.lines.reduce((sum, l) => (gone(l.id, l.soldOut) ? sum : sum + l.price * BigInt(l.quantity)), 0n)
  const total = subtotal + (pickup ? 0n : o.deliveryFee)
  const act = async (name: string, call: () => Promise<{ order?: Order }>) => {
    setPending(name)
    setError(null)
    try {
      const res = await call()
      if (res.order) setCurrent(res.order)
      setSoldOut([])
      setConfirmCancel(false)
      onChange()
    } catch (err) {
      setError(errorCode(err))
    } finally {
      setPending(null)
    }
  }
  const id = { orderId: o.id }
  const button = (name: string, label: string, call: () => Promise<{ order?: Order }>, palette = 'ink', variant: 'solid' | 'outline' = 'solid') => (
    <Button key={name} size="lg" colorPalette={palette} variant={variant} loading={pending === name} disabled={pending !== null && pending !== name} onClick={() => void act(name, call)}>
      {label}
    </Button>
  )
  const canCancel =
    viewer === 'buyer'
      ? o.status === OrderStatus.PLACED || o.status === OrderStatus.CHANGED || o.status === OrderStatus.ACCEPTED
      : o.status === OrderStatus.CHANGED || o.status === OrderStatus.ACCEPTED || o.status === OrderStatus.READY
  const choosing = viewer === 'store' && o.status === OrderStatus.PLACED
  const contact =
    viewer === 'buyer'
      ? { phone: o.storePhone, label: t('orders.contactStore'), text: t('orders.storeText', { store: o.storeName, name: o.buyerName, code: o.code }) }
      : { phone: o.buyerPhone, label: t('orders.contactBuyer'), text: t('orders.buyerText', { store: o.storeName, name: o.buyerName, code: o.code }) }

  return (
    <Stack gap="4" data-testid="order-detail">
      <Button alignSelf="flex-start" variant="ghost" colorPalette="ink" minH="11" px="2" onClick={onBack}>
        ← {t('orders.back')}
      </Button>
      <Stack gap="2">
        <Heading as="h2" size="lg">
          {t('orders.title', { code: o.code })}
        </Heading>
        <Box>
          <StatusBadge order={o} viewer={viewer} />
        </Box>
        <Text fontSize="sm" color="ink.600">
          {viewer === 'buyer' ? t('orders.from', { name: o.storeName }) : t('orders.by', { name: o.buyerName })} · {t('orders.placedAt', { date: formatDate(o.createdAt) })}
        </Text>
        {o.status === OrderStatus.PLACED && o.answerBy && (
          <Text fontSize="sm">{viewer === 'store' ? t('orders.answerByStore', { time: formatDate(o.answerBy) }) : t('orders.answerBy', { time: formatDate(o.answerBy) })}</Text>
        )}
        {o.status === OrderStatus.CHANGED && o.answerBy && (
          <Text fontSize="sm" fontWeight={viewer === 'buyer' ? 'semibold' : undefined}>
            {viewer === 'buyer' ? t('orders.confirmBy', { time: formatDate(o.answerBy) }) : t('orders.confirmByStore', { time: formatDate(o.answerBy) })}
          </Text>
        )}
      </Stack>

      <Box bg="white" borderWidth="1px" borderColor="ink.100" rounded="2xl" p="4">
        <Stack gap="3">
          {choosing && <Text fontSize="sm" fontWeight="semibold">{t('orders.markSoldOut')}</Text>}
          {o.lines.map((l) => (
            <Flex key={l.id.toString()} justify="space-between" gap="3" align="flex-start" data-testid="order-line">
              {choosing ? (
                <Checkbox.Root
                  checked={soldOut.includes(l.id)}
                  onCheckedChange={(e) => setSoldOut((ids) => (e.checked === true ? [...ids, l.id] : ids.filter((x) => x !== l.id)))}
                  colorPalette="red"
                  alignItems="flex-start"
                  minH="11"
                >
                  <Checkbox.HiddenInput />
                  <Checkbox.Control mt="0.5" />
                  <Checkbox.Label fontWeight="normal" textDecoration={soldOut.includes(l.id) ? 'line-through' : undefined}>
                    {l.name}
                    <Text as="span" display="block" fontSize="sm" color="ink.600">
                      {t('orders.lineTotal', { quantity: l.quantity, unit: l.unit, price: rupiah(l.price) })}
                    </Text>
                  </Checkbox.Label>
                </Checkbox.Root>
              ) : (
                <Box minW="0" textDecoration={l.soldOut ? 'line-through' : undefined} color={l.soldOut ? 'ink.500' : undefined}>
                  <Text>{l.name}</Text>
                  <Text fontSize="sm" color="ink.600">
                    {t('orders.lineTotal', { quantity: l.quantity, unit: l.unit, price: rupiah(l.price) })}
                  </Text>
                </Box>
              )}
              {gone(l.id, l.soldOut) ? (
                <Badge colorPalette="red" variant="subtle" flexShrink={0}>
                  {t('orders.soldOut')}
                </Badge>
              ) : (
                <Text fontWeight="semibold" flexShrink={0}>
                  {rupiah(l.price * BigInt(l.quantity))}
                </Text>
              )}
            </Flex>
          ))}
          <Stack gap="1" borderTopWidth="1px" borderColor="ink.100" pt="3">
            <Flex justify="space-between">
              <Text>{t('cart.subtotal')}</Text>
              <Text>{rupiah(subtotal)}</Text>
            </Flex>
            {!pickup && (
              <Flex justify="space-between">
                <Text>{t('cart.deliveryFee')}</Text>
                <Text>{o.deliveryFee > 0n ? rupiah(o.deliveryFee) : t('cart.free')}</Text>
              </Flex>
            )}
            <Flex justify="space-between" fontWeight="bold" fontSize="lg">
              <Text>{soldOut.length > 0 ? t('orders.newTotal') : t('cart.total')}</Text>
              <Text data-testid="order-total">{rupiah(total)}</Text>
            </Flex>
          </Stack>
        </Stack>
      </Box>

      <Stack gap="1" fontSize="sm">
        <Text>{pickup ? t('orders.pickupAt', { address: `${o.storeName}, ${o.storeAddress}` }) : t('orders.deliverTo', { address: o.address })}</Text>
        {o.note && <Text>{t('orders.note', { note: o.note })}</Text>}
        {pickup && viewer === 'buyer' && open.has(o.status) && <Text fontWeight="semibold">{t('orders.showCode', { code: o.code })}</Text>}
        <Text color="ink.600">{t('orders.payNote')}</Text>
      </Stack>

      <ErrorAlert code={error} />
      {viewer === 'store' && o.status === OrderStatus.PLACED && (
        <>
          {button('accept', soldOut.length > 0 ? t('orders.acceptChanged') : t('orders.accept'), () => orderClient.acceptOrder({ ...id, soldOutLineIds: soldOut }))}
          {button('reject', t('orders.reject'), () => orderClient.rejectOrder(id), 'red', 'outline')}
        </>
      )}
      {viewer === 'store' &&
        o.status === OrderStatus.ACCEPTED &&
        button('ready', pickup ? t('orders.readyPickup') : t('orders.readyDelivery'), () => orderClient.markOrderReady(id))}
      {viewer === 'store' &&
        o.status === OrderStatus.READY &&
        button('handed', pickup ? t('orders.handedPickup') : t('orders.handedDelivery'), () => orderClient.markOrderHandedOver(id))}
      {viewer === 'buyer' && o.status === OrderStatus.CHANGED && button('confirm', t('orders.confirmChange'), () => orderClient.confirmOrderChange(id))}
      {viewer === 'buyer' && (o.status === OrderStatus.READY || o.status === OrderStatus.HANDED_OVER) && (
        <>
          {button('received', t('orders.received'), () => orderClient.confirmOrderReceived(id), 'green')}
          <Text fontSize="xs" color="ink.600">
            {t('orders.receivedAuto')}
          </Text>
        </>
      )}
      {canCancel &&
        (confirmCancel ? (
          <Stack gap="2" bg="red.50" rounded="xl" p="4">
            <Text>{t('orders.confirmCancel')}</Text>
            {button('cancel', t('orders.yesCancel'), () => orderClient.cancelOrder(id), 'red')}
            <Button size="lg" variant="ghost" colorPalette="ink" onClick={() => setConfirmCancel(false)}>
              {t('orders.keep')}
            </Button>
          </Stack>
        ) : (
          <Button size="lg" variant="ghost" colorPalette="red" onClick={() => setConfirmCancel(true)} disabled={pending !== null}>
            {t('orders.cancel')}
          </Button>
        ))}
      {contact.phone && <WhatsAppButton phone={contact.phone} label={contact.label} text={contact.text} />}
    </Stack>
  )
}
