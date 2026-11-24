import { Box, Image, Text } from '@chakra-ui/react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import type { Product, ProductPhoto } from './gen/haitukang/v1/store_pb'
import { useFormatRupiah } from './money'

// PhotoBox is a product's photo, or a plain box saying it has none (or
// that it could not be loaded).
export function PhotoBox({ photo, alt, size }: { photo?: Pick<ProductPhoto, 'url'>; alt: string; size?: string }) {
  const { t } = useTranslation()
  const [failed, setFailed] = useState<string | null>(null)
  const shown = photo && failed !== photo.url ? photo : undefined
  return (
    <Box
      flexShrink={0}
      w={size ?? 'full'}
      h={size}
      aspectRatio={size ? undefined : 4 / 3}
      bg="ink.50"
      rounded="lg"
      overflow="hidden"
      display="flex"
      alignItems="center"
      justifyContent="center"
    >
      {shown ? (
        <Image src={shown.url} alt={alt} w="full" h="full" objectFit={size ? 'cover' : 'contain'} loading="lazy" onError={() => setFailed(shown.url)} />
      ) : (
        <Text fontSize="xs" color="ink.500" textAlign="center" px="2">
          {t('shop.noPhoto')}
        </Text>
      )}
    </Box>
  )
}

// PriceLine is "Rp 15.000 / batang".
export function PriceLine({ product, size }: { product: Product; size?: string }) {
  const { t } = useTranslation()
  const rupiah = useFormatRupiah()
  return (
    <Text fontWeight="bold" fontSize={size ?? 'md'}>
      {t('shop.perUnit', { price: rupiah(product.details?.price ?? 0n), unit: product.details?.unit ?? '' })}
    </Text>
  )
}
