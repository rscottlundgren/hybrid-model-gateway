// k6 load test for the gateway's chat endpoint.
//
//   SCENARIO=steady  5 minutes at 1 request/s: 90% short hmg-auto prompts
//                    (answered at home), 10% hmg-bedrock. Fails if more
//                    than 1% of requests fail or p95 latency passes 5 s.
//   SCENARIO=burn    6 minutes: 2 requests/s pinned to hmg-home plus 6 a
//                    minute to hmg-bedrock. Run it with the home model
//                    stopped: the pinned requests get 503s, far past the
//                    SLO's fast-burn threshold, so the fast-burn alert
//                    fires and emails (ADR-0008).
//   SCENARIO=gameday 16 minutes (or DURATION) at 6 requests a minute to hmg-auto, while
//                    the FIS experiment cuts the tunnel (issue #6): every
//                    request should succeed, from home before and after,
//                    from Bedrock during.
//
// Bedrock traffic stays at 6 a minute in all three: this account's Bedrock
// quota for Haiku 4.5 is 10 requests a minute (found by the first steady
// run, which sent 18 and had 43 throttled).
//
// Needs HMG_API_KEY (a key from hmg-keys); HMG_BASE_URL defaults to the
// live gateway. Answers are kept short: the point is traffic, not text.
//
//   HMG_API_KEY=... k6 run -e SCENARIO=steady load/chat.js

import http from "k6/http";
import { check } from "k6";
import exec from "k6/execution";

const base = __ENV.HMG_BASE_URL || "https://api.hmg.studioelif.dev/v1";
const key = __ENV.HMG_API_KEY;
const scenario = __ENV.SCENARIO || "steady";

if (!key) {
  throw new Error("set HMG_API_KEY");
}

const scenarios = {
  steady: {
    steady: {
      executor: "constant-arrival-rate",
      exec: "steady",
      rate: 1,
      timeUnit: "1s",
      duration: "5m",
      preAllocatedVUs: 5,
      maxVUs: 20,
    },
  },
  gameday: {
    gameday: {
      executor: "constant-arrival-rate",
      exec: "gameday",
      rate: 6,
      timeUnit: "1m",
      duration: __ENV.DURATION || "16m",
      preAllocatedVUs: 3,
      maxVUs: 10,
    },
  },
  burn: {
    pinned_home: {
      executor: "constant-arrival-rate",
      exec: "pinnedHome",
      rate: 2,
      timeUnit: "1s",
      duration: "6m",
      preAllocatedVUs: 5,
      maxVUs: 20,
    },
    bedrock: {
      executor: "constant-arrival-rate",
      exec: "bedrock",
      rate: 6,
      timeUnit: "1m",
      duration: "6m",
      preAllocatedVUs: 5,
      maxVUs: 20,
    },
  },
};

export const options = {
  scenarios: scenarios[scenario],
  thresholds:
    scenario === "steady"
      ? { http_req_failed: ["rate<0.01"], http_req_duration: ["p(95)<5000"] }
      : scenario === "gameday"
        ? { http_req_failed: ["rate==0"] }
        : {},
  summaryTrendStats: ["avg", "p(50)", "p(95)", "max"],
};

const prompts = [
  "Name a sorting algorithm.",
  "What is a mutex, in one line?",
  "Say hello in French.",
  "What does HTTP 503 mean?",
  "Name a prime number above 50.",
];

function chat(model, tag) {
  const body = JSON.stringify({
    model,
    max_tokens: 12,
    messages: [{ role: "user", content: prompts[Math.floor(Math.random() * prompts.length)] }],
  });
  const res = http.post(`${base}/chat/completions`, body, {
    headers: { Authorization: `Bearer ${key}`, "Content-Type": "application/json" },
    tags: { model: tag },
    timeout: "120s",
  });
  check(res, { "status 200": (r) => r.status === 200 }, { model: tag });
  return res;
}

// Every tenth request goes to Bedrock, exactly, so the rate never drifts
// over the quota the way a random 10% could.
export function steady() {
  if (exec.scenario.iterationInTest % 10 !== 0) {
    chat("hmg-auto", "hmg-auto");
  } else {
    chat("hmg-bedrock", "hmg-bedrock");
  }
}

export function pinnedHome() {
  chat("hmg-home", "hmg-home");
}

export function gameday() {
  chat("hmg-auto", "hmg-auto");
}

export function bedrock() {
  chat("hmg-bedrock", "hmg-bedrock");
}
