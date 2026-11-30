import { AdminError } from './api';
import type { AgentPricing } from './api';

const number = new Intl.NumberFormat('zh-TW');

export function currencyFractionDigits(currency: string) {
  return new Intl.NumberFormat('zh-TW', { style: 'currency', currency }).resolvedOptions().maximumFractionDigits ?? 2;
}

function splitMinor(amountMinor: string, currency: string) {
  const digits = currencyFractionDigits(currency);
  const amount = BigInt(amountMinor);
  const scale = 10n ** BigInt(digits);
  return {
    whole: amount / scale,
    fraction: digits ? `.${(amount % scale).toString().padStart(digits, '0')}` : '',
  };
}

export function priceInput(pricing: AgentPricing) {
  const { whole, fraction } = splitMinor(pricing.amount_minor, pricing.currency);
  return `${whole}${fraction}`;
}

export function formatAgentPrice(pricing: AgentPricing) {
  if (pricing.kind === 'free') return '免費';
  const { whole, fraction } = splitMinor(pricing.amount_minor, pricing.currency);
  return `${pricing.currency} ${number.format(whole)}${fraction}`;
}

export function readPriceMinor(amount: string, currency: string) {
  if (!/^[A-Z]{3}$/.test(currency) || !/^\d+(?:\.\d+)?$/.test(amount)) throw new AdminError(400, 'invalid_request');
  const digits = currencyFractionDigits(currency);
  const [whole, fraction = ''] = amount.split('.');
  if (fraction.length > digits) throw new AdminError(400, 'invalid_request');
  const minor = BigInt(`${whole}${fraction.padEnd(digits, '0')}`);
  if (minor < 1n || minor > 9223372036854775807n) throw new AdminError(400, 'invalid_request');
  return minor.toString();
}
