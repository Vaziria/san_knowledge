import { Badge, Box, Button, chakra, Field, Flex, Heading, Input, Stack, Text } from '@chakra-ui/react'
import { useCallback, useEffect, useRef, useState, type FormEvent } from 'react'
import { useTranslation } from 'react-i18next'
import { errorCode, storeClient } from './api'
import { serviceName } from './catalog'
import { addToCart, cartSubtotal, useCart } from './cart'
import { CartView, Stepper } from './CartView'
import { ErrorAlert, ServiceSelect, SuccessAlert, WhatsAppButton } from './components'
import type { ProductListing } from './gen/haitukang/v1/store_pb'
import type { ErrorCode } from './i18n/id'
import { useFormatRupiah } from './money'
import { OrderList } from './Orders'
import { PhotoBox, PriceLine } from './ProductParts'

// Shop: find repair materials partner stores sell (acceptance HT-015), by
// words, kind of work and area; put one store's products in the cart and
// order them (HT-016). Payment is between the buyer and the store.
export function Shop() {
  const { t } = useTranslation()
  const [query, setQuery] = useState('')
  const [service, setService] = useState('')
  const [area, setArea] = useState('')
  const [list, setList] = useState<ProductListing[] | null>(null)
  const [error, setError] = useState<ErrorCode | null>(null)
  const [pending, setPending] = useState(false)
  const [open, setOpen] = useState<ProductListing | null>(null)
  const [view, setView] = useState<'list' | 'cart' | 'orders'>('list')
  const [openOrder, setOpenOrder] = useState<bigint | null>(null)
  const [ordered, setOrdered] = useState(false)
  const scrolled = useRef(0)

  const search = useCallback(async (query: string, service: string, area: string) => {
    setPending(true)
    setError(null)
    try {
      setList((await storeClient.searchProducts({ query, service, area })).listings)
    } catch (err) {
      setError(errorCode(err))
    } finally {
      setPending(false)
    }
  }, [])
  useEffect(() => void search('', '', ''), [search])

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault()
    void search(query.trim(), service, area.trim())
  }
  const show = (listing: ProductListing) => {
    scrolled.current = window.scrollY
    setOpen(listing)
    window.scrollTo(0, 0)
  }
  const back = () => {
    setOpen(null)
    setView('list')
    setOrdered(false)
    window.requestAnimationFrame(() => window.scrollTo(0, scrolled.current))
  }
  const go = (to: 'cart' | 'orders') => {
    if (view === 'list' && !open) scrolled.current = window.scrollY
    setOpen(null)
    setView(to)
    setOpenOrder(null)
    window.scrollTo(0, 0)
  }

  if (view === 'cart') {
    return (
      <CartView
        onBack={back}
        onOrdered={(o) => {
          setView('orders')
          setOpenOrder(o.id)
          setOrdered(true)
          window.scrollTo(0, 0)
        }}
      />
    )
  }
  if (view === 'orders') {
    return (
      <Stack gap="4">
        {openOrder === null && (
          <>
            <Button alignSelf="flex-start" variant="ghost" colorPalette="ink" minH="11" px="2" onClick={back}>
              ← {t('shop.back')}
            </Button>
            <Heading as="h2" size="lg">
              {t('shop.myOrders')}
            </Heading>
          </>
        )}
        <SuccessAlert text={ordered && openOrder !== null ? t('orders.done') : null} />
        <OrderList
          viewer="buyer"
          openId={openOrder}
          onOpen={(id) => {
            setOrdered(false)
            setOpenOrder(id)
            window.scrollTo(0, 0)
          }}
        />
      </Stack>
    )
  }
  if (open) return <ProductDetail listing={open} onBack={back} onCart={() => go('cart')} />
  return (
    <Stack gap="5">
      <CartBar onCart={() => go('cart')} onOrders={() => go('orders')} />
      <form onSubmit={submit}>
        <Stack gap="4">
          <Field.Root>
            <Field.Label>{t('shop.query')}</Field.Label>
            <Input size="lg" type="search" value={query} onChange={(e) => setQuery(e.currentTarget.value)} placeholder={t('shop.queryPlaceholder')} />
          </Field.Root>
          <ServiceSelect value={service} onChange={setService} allowAll />
          <Field.Root>
            <Field.Label>{t('common.area')}</Field.Label>
            <Input size="lg" value={area} onChange={(e) => setArea(e.currentTarget.value)} placeholder={t('common.areaPlaceholder')} />
          </Field.Root>
          <Button type="submit" size="lg" colorPalette="ink" loading={pending}>
            {t('shop.search')}
          </Button>
        </Stack>
      </form>
      <ErrorAlert code={error} />
      {list && list.length === 0 && <Text color="ink.500">{t('shop.none')}</Text>}
      <Stack gap="3">
        {list?.map((l) => l.product && <ProductCard key={l.product.id.toString()} listing={l} onOpen={() => show(l)} />)}
      </Stack>
    </Stack>
  )
}

function ProductCard({ listing, onOpen }: { listing: ProductListing; onOpen: () => void }) {
  const { t } = useTranslation()
  const product = listing.product!
  const store = listing.store?.profile
  return (
    <chakra.button
      type="button"
      onClick={onOpen}
      textAlign="start"
      w="full"
      bg="white"
      borderWidth="1px"
      borderColor="ink.100"
      rounded="xl"
      p="3"
      _hover={{ borderColor: 'ink.300' }}
      data-testid="product-card"
    >
      <Flex gap="3" align="flex-start">
        <PhotoBox photo={product.photos[0]} alt={product.details?.name ?? ''} size="24" />
        <Stack gap="1" minW="0" flex="1">
          <Text fontWeight="semibold" lineClamp={2}>
            {product.details?.name}
          </Text>
          <PriceLine product={product} />
          <Text fontSize="sm" color="ink.600" truncate>
            {store?.name} · {store?.area}
          </Text>
          {!product.details?.available && (
            <Badge alignSelf="flex-start" colorPalette="red" variant="subtle">
              {t('shop.soldOut')}
            </Badge>
          )}
        </Stack>
      </Flex>
    </chakra.button>
  )
}

// CartBar is the cart's count and a way to it, and to the buyer's orders.
function CartBar({ onCart, onOrders }: { onCart: () => void; onOrders: () => void }) {
  const { t } = useTranslation()
  const rupiah = useFormatRupiah()
  const cart = useCart()
  return (
    <Stack gap="2">
      {cart && (
        <Flex bg="ochre.50" borderWidth="1px" borderColor="ochre.200" rounded="xl" p="3" gap="3" align="center" justify="space-between" data-testid="cart-bar">
          <Box minW="0">
            <Text fontSize="sm" fontWeight="semibold" lineClamp={2}>
              {t('shop.cartBar', { count: cart.lines.reduce((n, l) => n + l.quantity, 0), store: cart.storeName })}
            </Text>
            <Text fontSize="sm">{rupiah(cartSubtotal(cart))}</Text>
          </Box>
          <Button size="sm" minH="11" colorPalette="ink" onClick={onCart} flexShrink={0}>
            {t('shop.viewCart')}
          </Button>
        </Flex>
      )}
      <Button size="md" minH="11" variant="outline" colorPalette="ink" onClick={onOrders}>
        {t('shop.myOrders')}
      </Button>
    </Stack>
  )
}

// AddToCart puts a quantity of an available product in the cart; a
// product of another store asks first, as an order is one store's.
function AddToCart({ listing, onCart }: { listing: ProductListing; onCart: () => void }) {
  const { t } = useTranslation()
  const cart = useCart()
  const [quantity, setQuantityHere] = useState(1)
  const [result, setResult] = useState<'added' | 'other-store' | 'full' | null>(null)
  const add = (replace = false) => setResult(addToCart(listing, quantity, replace))
  return (
    <Stack gap="3" data-testid="add-to-cart">
      <Flex gap="3" align="center" wrap="wrap">
        <Text fontWeight="semibold">{t('shop.quantity')}</Text>
        <Stepper value={quantity} onChange={setQuantityHere} label={t('shop.quantity')} />
      </Flex>
      <Button size="lg" colorPalette="ink" onClick={() => add()}>
        {t('shop.addToCart')}
      </Button>
      {result === 'added' && (
        <Flex gap="3" align="center" justify="space-between" wrap="wrap" role="status">
          <Text color="green.700" fontWeight="semibold">
            {t('shop.added')}
          </Text>
          <Button size="sm" minH="11" variant="outline" colorPalette="ink" onClick={onCart}>
            {t('shop.viewCart')}
          </Button>
        </Flex>
      )}
      {result === 'full' && <Text color="red.700">{t('shop.cartFull')}</Text>}
      {result === 'other-store' && cart && (
        <Stack gap="2" bg="orange.50" rounded="xl" p="4" role="alert">
          <Text>{t('shop.otherStore', { store: cart.storeName })}</Text>
          <Button size="lg" colorPalette="orange" onClick={() => add(true)}>
            {t('shop.replaceCart')}
          </Button>
          <Button size="lg" variant="outline" colorPalette="ink" onClick={onCart}>
            {t('shop.viewCart')}
          </Button>
        </Stack>
      )}
    </Stack>
  )
}

function ProductDetail({ listing, onBack, onCart }: { listing: ProductListing; onBack: () => void; onCart: () => void }) {
  const { t } = useTranslation()
  const rupiah = useFormatRupiah()
  const product = listing.product!
  const details = product.details
  const store = listing.store
  const profile = store?.profile
  return (
    <Stack gap="5" data-testid="product-detail">
      <Button alignSelf="flex-start" variant="ghost" colorPalette="ink" minH="11" px="2" onClick={onBack}>
        ← {t('shop.back')}
      </Button>
      {product.photos.length === 0 ? (
        <PhotoBox alt={details?.name ?? ''} />
      ) : (
        <Stack gap="2">
          <Flex overflowX="auto" gap="2" scrollSnapType="x mandatory" rounded="lg">
            {product.photos.map((photo, i) => (
              <Box key={photo.id.toString()} flex="0 0 100%" scrollSnapAlign="start">
                <PhotoBox photo={photo} alt={t('shop.photo', { n: i + 1, count: product.photos.length })} />
              </Box>
            ))}
          </Flex>
          {product.photos.length > 1 && (
            <Text fontSize="sm" color="ink.600">
              {t('shop.swipe')}
            </Text>
          )}
        </Stack>
      )}
      <Stack gap="2">
        <Heading as="h2" size="lg">
          {details?.name}
        </Heading>
        <PriceLine product={product} size="xl" />
        <Flex gap="2" wrap="wrap">
          <Badge colorPalette="ochre" variant="subtle" size="md">
            {serviceName(t, details?.service ?? '')}
          </Badge>
          {!details?.available && (
            <Badge colorPalette="red" variant="subtle" size="md">
              {t('shop.soldOut')}
            </Badge>
          )}
        </Flex>
        {details?.description && <Text whiteSpace="pre-wrap">{details.description}</Text>}
      </Stack>
      {details?.available && <AddToCart listing={listing} onCart={onCart} />}
      <Box bg="white" borderWidth="1px" borderColor="ink.100" rounded="2xl" p="5">
        <Stack gap="2">
          <Heading as="h3" size="md">
            {profile?.name}
          </Heading>
          <Text fontSize="sm" color="ink.600">
            {profile?.area} · {profile?.address}
          </Text>
          {profile?.pickup && <Text fontSize="sm">{t('shop.pickup')}</Text>}
          {profile?.delivers && (
            <Text fontSize="sm">
              {profile.deliveryFee > 0n ? t('shop.delivers', { fee: rupiah(profile.deliveryFee) }) : t('shop.deliversFree')}
              {profile.deliveryAreas && (
                <>
                  <br />
                  {t('shop.deliveryAreas', { areas: profile.deliveryAreas })}
                </>
              )}
            </Text>
          )}
          <Text fontSize="sm" color="ink.600" pt="1">
            {t('shop.payNote')}
          </Text>
          {store && (
            <Box pt="2">
              <WhatsAppButton
                phone={store.phone}
                label={t('shop.contact')}
                text={t('shop.contactText', { store: profile?.name ?? '', product: details?.name ?? '' })}
              />
            </Box>
          )}
        </Stack>
      </Box>
    </Stack>
  )
}
