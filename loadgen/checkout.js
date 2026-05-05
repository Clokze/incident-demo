import http from 'k6/http';
import { check, sleep } from 'k6';
import { SharedArray } from 'k6/data';

const URL = __ENV.CHECKOUT_URL || 'http://checkout-svc:8080';

export const options = {
    scenarios: {
        steady: {
            executor: 'constant-arrival-rate',
            rate: 20, timeUnit: '1s',
            duration: '60m',
            preAllocatedVUs: 50,
            maxVUs: 200,
        },
    },
    thresholds: {
        http_req_duration: ['p(99)<500'],
    },
};

const skus = new SharedArray('skus', () =>
    Array.from({length: 1000}, (_, i) => `SKU-${String(i).padStart(7, '0')}`));

export default function () {
    const cart = {
        lines: Array.from({length: 10}, () => ({
            sku: skus[Math.floor(Math.random() * skus.length)],
            qty: 1,
        })),
    };
    const res = http.post(`${URL}/checkout`, JSON.stringify(cart),
        { headers: { 'Content-Type': 'application/json' } });
    check(res, { 'status 200': (r) => r.status === 200 });
    sleep(0.05);
}
