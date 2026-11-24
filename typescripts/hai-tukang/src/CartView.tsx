import { Box, Button, Field, Flex, Heading, HStack, IconButton, Input, Stack, Text, Textarea } from '@chakra-ui/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { errorCode, orderClient } from './api'
import { cartSubtotal, clearCart, keepDelivery, lastDelivery, maxQuantity, removeLine, setQuantity, useCart } from './cart'
import { ErrorAlert } from './components'
import { Handover, type Order } from './gen/haitukang/v1/order_pb'
import type { ErrorCode } from './i18n/id'
import { useFormatRupiah } from './money'
import { PhotoBox } from './ProductParts'

// Stepper is a quantity with − and + buttons around it.
export function Stepper({ value, onChange, label }: { value: number; onChange: (n: number) => void; label: string }) {
  const { t } = useTranslation()
  return (
    <HStack gap="1" role="group" aria-label={label}>
      <IconButton size="sm" minW="10" minH="10" variant="outline" colorPalette="ink" aria-label={t('shop.less')} disabled={value <= 1} onClick={() => onChange(value - 1)}>
        −
      </IconButton>
      <Input
        size="sm"
        w="16"
        h="10"
        textAlign="center"
        inputMode="numeric"
        aria-label={label}
        value={String(value)}
        onChange={(e) => {
          const n = Number(e.currentTarget.value.replace(/\D/g, ''))
          if (n >= 1) onChange(Math.min(maxQuantity, n))
        }}
      />
      <IconButton size="sm" minW="10" minH="10" variant="outline" colorPalette="ink" aria-label={t('shop.more')} disabled={value >= maxQuantity} onClick={() => onChange(value + 1)}>
        +
      </IconButton>
    </HStack>
  )
}

// CartView is the cart and its checkout (acceptance HT-016): the way of
// getting the order, the address of a delivery, the totals.
export function CartView({ onBack, onOrdered }: { onBack: () => void; onOrdered: (o: Order) => void }) {
  const { t } = useTranslation()
  const rupiah = useFormatRupiah()
  const cart = useCart()
  const saved = lastDelivery()
  const [handover, setHandover] = useState<Handover | null>(null)
  const [address, setAddress] = useState(saved.address)
  const [note, setNote] = useState(saved.note)
  const [pending, setPending] = useState(false)
  const [error, setError] = useState<ErrorCode | null>(null)
  const [noHandover, setNoHandover] = useState(false)

  if (!cart) {
    return (
      <Stack gap="4">
        <Button alignSelf="flex-start" variant="ghost" colorPalette="ink" minH="11" px="2" onClick={onBack}>
          ← {t('shop.back')}
        </Button>
        <Text color="ink.500">{t('cart.empty')}</Text>
      </Stack>
    )
  }
  const offered = [cart.pickup && Handover.PICKUP, cart.delivers && Handover.DELIVERY].filter((h): h is Handover => h !== false)
  const chosen = handover ?? (offered.length === 1 ? offered[0] : null)
  const delivery = chosen === Handover.DELIVERY
  const subtotal = cartSubtotal(cart)
  const fee = delivery ? BigInt(cart.deliveryFee) : 0n

  const order = async () => {
    setError(null)
    setNoHandover(chosen === null)
    if (chosen === null) return
    setPending(true)
    try {
      const res = await orderClient.placeOrder({
        storeId: BigInt(cart.storeId),
        lines: cart.lines.map((l) => ({ productId: BigInt(l.productId), quantity: l.quantity })),
        handover: chosen,
        address: delivery ? address.trim() : '',
        note: note.trim(),
      })
      if (delivery) keepDelivery(address.trim(), note.trim())
      clearCart()
      if (res.order) onOrdered(res.order)
    } catch (err) {
      setError(errorCode(err))
    } finally {
      setPending(false)
    }
  }

  return (
    <Stack gap="4" data-testid="cart">
      <Button alignSelf="flex-start" variant="ghost" colorPalette="ink" minH="11" px="2" onClick={onBack}>
        ← {t('shop.back')}
      </Button>
      <Box>
        <Heading as="h2" size="lg">
          {t('cart.title')}
        </Heading>
        <Text color="ink.600">{t('cart.from', { store: cart.storeName })}</Text>
      </Box>
      <Stack gap="3">
        {cart.lines.map((l) => (
          <Box key={l.productId} bg="white" borderWidth="1px" borderColor="ink.100" rounded="xl" p="3" data-testid="cart-line">
            <Flex gap="3" align="flex-start">
              <PhotoBox photo={l.photoUrl ? { url: l.photoUrl } : undefined} alt={l.name} size="16" />
              <Stack gap="2" minW="0" flex="1">
                <Box>
                  <Text fontWeight="semibold" lineClamp={2}>
                    {l.name}
                  </Text>
                  <Text fontSize="sm" color="ink.600">
                    {t('shop.perUnit', { price: rupiah(BigInt(l.price)), unit: l.unit })}
                  </Text>
                </Box>
                <Flex justify="space-between" align="center" gap="2" wrap="wrap">
                  <Stepper value={l.quantity} onChange={(n) => setQuantity(l.productId, n)} label={t('shop.quantity')} />
                  <Text fontWeight="semibold">{rupiah(BigInt(l.price) * BigInt(l.quantity))}</Text>
                </Flex>
              </Stack>
              <IconButton size="sm" minW="10" minH="10" variant="ghost" colorPalette="red" aria-label={t('cart.remove', { name: l.name })} onClick={() => removeLine(l.productId)}>
                ✕
              </IconButton>
            </Flex>
          </Box>
        ))}
      </Stack>

      <Box bg="white" borderWidth="1px" borderColor="ink.100" rounded="2xl" p="4">
        <Stack gap="4">
          <Box role="group" aria-label={t('cart.handover')}>
            <Text fontWeight="semibold" mb="2">
              {t('cart.handover')}
            </Text>
            <HStack gap="2">
              {offered.map((h) => (
                <Button
                  key={h}
                  flex="1"
                  size="lg"
                  colorPalette="ink"
                  variant={chosen === h ? 'solid' : 'outline'}
                  aria-pressed={chosen === h}
                  onClick={() => {
                    setHandover(h)
                    setNoHandover(false)
                  }}
                >
                  {h === Handover.PICKUP ? t('cart.pickup') : t('cart.delivery')}
                </Button>
              ))}
            </HStack>
            {noHandover && (
              <Text color="red.700" fontSize="sm" mt="2" role="alert">
                {t('cart.chooseHandover')}
              </Text>
            )}
          </Box>
          {delivery && (
            <Field.Root required>
              <Field.Label>{t('cart.address')}</Field.Label>
              <Textarea size="lg" rows={2} value={address} onChange={(e) => setAddress(e.currentTarget.value)} placeholder={t('cart.addressPlaceholder')} maxLength={300} />
            </Field.Root>
          )}
          <Field.Root>
            <Field.Label>{t('cart.note')}</Field.Label>
            <Input size="lg" value={note} onChange={(e) => setNote(e.currentTarget.value)} placeholder={t('cart.notePlaceholder')} maxLength={200} />
          </Field.Root>
          <Stack gap="1" borderTopWidth="1px" borderColor="ink.100" pt="3">
            <Flex justify="space-between">
              <Text>{t('cart.subtotal')}</Text>
              <Text>{rupiah(subtotal)}</Text>
            </Flex>
            {delivery && (
              <Flex justify="space-between">
                <Text>{t('cart.deliveryFee')}</Text>
                <Text>{fee > 0n ? rupiah(fee) : t('cart.free')}</Text>
              </Flex>
            )}
            <Flex justify="space-between" fontWeight="bold" fontSize="lg">
              <Text>{t('cart.total')}</Text>
              <Text data-testid="cart-total">{rupiah(subtotal + fee)}</Text>
            </Flex>
          </Stack>
          <Text fontSize="sm" color="ink.600">
            {t('cart.priceNote')}
          </Text>
        </Stack>
      </Box>
      <ErrorAlert code={error} />
      <Button size="lg" colorPalette="ink" loading={pending} onClick={() => void order()}>
        {t('cart.order')}
      </Button>
      <Button size="lg" variant="ghost" colorPalette="red" disabled={pending} onClick={() => clearCart()}>
        {t('cart.clear')}
      </Button>
    </Stack>
  )
}
