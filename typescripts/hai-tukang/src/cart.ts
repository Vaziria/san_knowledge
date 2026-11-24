import { useSyncExternalStore } from 'react'
import type { ProductListing } from './gen/haitukang/v1/store_pb'

// The cart lives on the phone (localStorage) until the buyer orders
// (acceptance HT-016): one store's products only. Ids and rupiah are kept
// as strings, since JSON has no bigint. Signing out empties it.
export type CartLine = { productId: string; name: string; unit: string; price: string; quantity: number; photoUrl: string }
export type Cart = {
  storeId: string
  storeName: string
  pickup: boolean
  delivers: boolean
  deliveryFee: string
  lines: CartLine[]
}

export const maxQuantity = 9999
export const maxLines = 50

const key = 'hai-tukang-cart'
const changed = 'hai-tukang:cart'

let cached: { raw: string | null; cart: Cart | null } = { raw: null, cart: null }

function read(): Cart | null {
  const raw = localStorage.getItem(key)
  if (raw !== cached.raw) {
    let cart: Cart | null = null
    try {
      cart = raw ? (JSON.parse(raw) as Cart) : null
    } catch {
      cart = null
    }
    cached = { raw, cart: cart && cart.lines?.length ? cart : null }
  }
  return cached.cart
}

function write(cart: Cart | null) {
  if (cart && cart.lines.length > 0) localStorage.setItem(key, JSON.stringify(cart))
  else localStorage.removeItem(key)
  window.dispatchEvent(new Event(changed))
}

function subscribe(onChange: () => void) {
  window.addEventListener(changed, onChange)
  window.addEventListener('storage', onChange)
  return () => {
    window.removeEventListener(changed, onChange)
    window.removeEventListener('storage', onChange)
  }
}

export function useCart() {
  return useSyncExternalStore(subscribe, read)
}

const clamp = (n: number) => Math.max(1, Math.min(maxQuantity, Math.floor(n) || 1))

function freshCart(listing: ProductListing): Cart {
  const p = listing.store?.profile
  return {
    storeId: (listing.store?.id ?? 0n).toString(),
    storeName: p?.name ?? '',
    pickup: p?.pickup ?? false,
    delivers: p?.delivers ?? false,
    deliveryFee: (p?.deliveryFee ?? 0n).toString(),
    lines: [],
  }
}

// addToCart adds quantity of a product; another store's product is not
// added while the cart holds this one's ("other-store"), nor a 51st product.
export function addToCart(listing: ProductListing, quantity: number, replace = false): 'added' | 'other-store' | 'full' {
  const current = read()
  const storeId = (listing.store?.id ?? 0n).toString()
  if (current && current.storeId !== storeId && !replace) return 'other-store'
  const cart = current && current.storeId === storeId ? { ...current, lines: [...current.lines] } : freshCart(listing)
  const product = listing.product!
  const id = product.id.toString()
  const at = cart.lines.findIndex((l) => l.productId === id)
  if (at >= 0) {
    cart.lines[at] = { ...cart.lines[at], quantity: clamp(cart.lines[at].quantity + quantity) }
  } else {
    if (cart.lines.length >= maxLines) return 'full'
    cart.lines.push({
      productId: id,
      name: product.details?.name ?? '',
      unit: product.details?.unit ?? '',
      price: (product.details?.price ?? 0n).toString(),
      quantity: clamp(quantity),
      photoUrl: product.photos[0]?.url ?? '',
    })
  }
  write(cart)
  return 'added'
}

export function setQuantity(productId: string, quantity: number) {
  const cart = read()
  if (!cart) return
  write({ ...cart, lines: cart.lines.map((l) => (l.productId === productId ? { ...l, quantity: clamp(quantity) } : l)) })
}

export function removeLine(productId: string) {
  const cart = read()
  if (!cart) return
  write({ ...cart, lines: cart.lines.filter((l) => l.productId !== productId) })
}

export function clearCart() {
  write(null)
}

export const cartSubtotal = (cart: Cart) => cart.lines.reduce((sum, l) => sum + BigInt(l.price) * BigInt(l.quantity), 0n)

// The last delivery address and note, filled in next time.
const deliveryKey = 'hai-tukang-delivery'

export function lastDelivery(): { address: string; note: string } {
  try {
    const saved = JSON.parse(localStorage.getItem(deliveryKey) ?? '{}')
    return { address: String(saved.address ?? ''), note: String(saved.note ?? '') }
  } catch {
    return { address: '', note: '' }
  }
}

export function keepDelivery(address: string, note: string) {
  localStorage.setItem(deliveryKey, JSON.stringify({ address, note }))
}

// forgetShopping empties the cart and the saved address: on signing out,
// the next person on this phone sees neither.
export function forgetShopping() {
  localStorage.removeItem(deliveryKey)
  clearCart()
}
