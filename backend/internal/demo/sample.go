package demo

func sampleFiles() []sourceFile {
	return []sourceFile{
		{path: "src/checkout.ts", base: checkoutBase, ours: checkoutOurs, theirs: checkoutTheirs},
		{path: "src/pricing.ts", base: pricingBase, ours: pricingOurs, theirs: pricingTheirs},
		{path: "services/orders/handler.go", base: handlerBase, ours: handlerOurs, theirs: handlerTheirs},
		{path: "services/loyalty.py", base: loyaltyBase, ours: loyaltyOurs, theirs: loyaltyTheirs},
		{path: "src/legacyCoupons.ts", base: legacyBase, ours: "", theirs: legacyTheirs},
		{path: "src/currency.ts", base: "", ours: currencyOurs, theirs: currencyTheirs},
		{path: "README.md", base: readmeBase, ours: readmeOurs, theirs: readmeTheirs},
	}
}

const checkoutBase = `import { priceCart } from './pricing'

export function validateCart(cart) {
  return cart.items.length > 0
}

export function checkout(cart, customer) {
  if (!validateCart(cart)) {
    throw new Error('Cart is empty')
  }
  const total = priceCart(cart, customer)
  return charge(customer, total)
}

function charge(customer, total) {
  return { customer: customer.id, total }
}

export function receipt(order) {
  return 'Order ' + order.id
}
`

const checkoutOurs = `import { priceCart } from './pricing'
import { withRetry } from './retry'

export function validateCart(cart) {
  if (!cart || !cart.items) return false
  return cart.items.length > 0
}

export function checkout(cart, customer) {
  if (!validateCart(cart)) {
    throw new Error('Cart is empty')
  }
  const total = priceCart(cart, customer)
  return withRetry(() => charge(customer, total), 3)
}

function charge(customer, total) {
  return { customer: customer.id, total }
}

export function receipt(order) {
  return 'Order ' + order.id
}

export function cancel(order) {
  return { ...order, status: 'cancelled' }
}
`

const checkoutTheirs = `import { priceCart } from './pricing'
import { convert } from './currency'

export function validateCart(cart) {
  return cart.items.length > 0
}

export function checkout(cart, customer) {
  if (!validateCart(cart)) {
    throw new Error('Cart is empty')
  }
  const total = priceCart(cart, customer)
  return charge(customer, convert(total, customer.currency))
}

function charge(customer, total) {
  return { customer: customer.id, total }
}

export function receipt(order) {
  return 'Order ' + order.id + ' (' + order.currency + ')'
}
`

const pricingBase = `export const TAX_RATE = 0.18

export function subtotal(cart) {
  return cart.items.reduce((sum, item) => sum + item.price, 0)
}

export function discount(amount, customer) {
  return customer.member ? amount * 0.1 : 0
}

export function priceCart(cart, customer) {
  const amount = subtotal(cart)
  const reduced = amount - discount(amount, customer)
  return reduced * (1 + TAX_RATE)
}
`

const pricingOurs = `export const TAX_RATE = 0.18

export function subtotal(cart) {
  return cart.items.reduce((sum, item) => sum + item.price * item.quantity, 0)
}

export function discount(amount, customer) {
  if (amount < 0) return 0
  return customer.member ? amount * 0.1 : 0
}

export function priceCart(cart, customer) {
  const amount = subtotal(cart)
  const reduced = Math.max(0, amount - discount(amount, customer))
  return reduced * (1 + TAX_RATE)
}
`

const pricingTheirs = `export const TAX_RATE = 0.18

export function subtotal(cart) {
  return cart.items.reduce((sum, item) => sum + item.price, 0)
}

const TIERS = { silver: 0.05, gold: 0.15 }

export function discount(amount, customer) {
  return amount * (TIERS[customer.tier] ?? 0)
}

export function priceCart(cart, customer) {
  const amount = subtotal(cart)
  const reduced = amount - discount(amount, customer)
  return round(reduced * (1 + TAX_RATE))
}

function round(value) {
  return Math.round(value * 100) / 100
}
`

const handlerBase = `package orders

type Handler struct {
	store Store
}

func (h *Handler) Create(order Order) error {
	return h.store.Save(order)
}

func (h *Handler) Find(id string) (Order, error) {
	return h.store.Get(id)
}

func normalize(order Order) Order {
	return order
}
`

const handlerOurs = `package orders

type Handler struct {
	store Store
}

func (h *Handler) Create(order Order) error {
	if err := order.Validate(); err != nil {
		return err
	}
	return h.store.Save(normalize(order))
}

func (h *Handler) Find(id string) (Order, error) {
	return h.store.Get(id)
}

func normalize(order Order) Order {
	order.ID = strings.TrimSpace(order.ID)
	return order
}
`

const handlerTheirs = `package orders

type Handler struct {
	store Store
	queue Queue
}

func (h *Handler) Create(order Order) error {
	h.queue.Publish("order.created", order.ID)
	return h.store.Save(order)
}

func (h *Handler) Find(id string) (Order, error) {
	return h.store.Get(id)
}

func normalize(order Order) Order {
	return order
}
`

const loyaltyBase = `class Loyalty:
    def points(self, total):
        return int(total)

    def redeem(self, points):
        return points / 100


def tier_for(points):
    return "gold" if points > 1000 else "silver"
`

const loyaltyOurs = `class Loyalty:
    def points(self, total):
        return max(0, int(total))

    def redeem(self, points):
        return points / 100


def tier_for(points):
    return "gold" if points > 1000 else "silver"
`

const loyaltyTheirs = `class Loyalty:
    def points(self, total, multiplier=1):
        return int(total * multiplier)

    def redeem(self, points):
        return points / 100


def tier_for(points):
    if points > 5000:
        return "platinum"
    return "gold" if points > 1000 else "silver"
`

const legacyBase = `export function applyCoupon(total, coupon) {
  return total - coupon.value
}
`

const legacyTheirs = `export function applyCoupon(total, coupon) {
  return Math.max(0, total - coupon.value)
}
`

const currencyOurs = `export function convert(amount, currency) {
  return { amount, currency }
}
`

const currencyTheirs = `const RATES = { INR: 1, USD: 0.012 }

export function convert(amount, currency = 'INR') {
  return amount * RATES[currency]
}
`

const readmeBase = `# Storefront

Run the service with npm start.

Orders are retried once.
`

const readmeOurs = `# Storefront

Run the service with npm start.

Orders are retried three times before they fail.
`

const readmeTheirs = `# Storefront

Run the service with npm start.

Orders are priced in the customer's own currency.
`
