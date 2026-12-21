/**
 * Stellar Full Lifecycle Example
 *
 * This example drives a complete Stellar testnet flow from TypeScript:
 * 1. FUND   - Create a claimable balance
 * 2. CLAIM  - Claim the balance by the designated claimant
 * 3. ATTEST - Optionally invoke an attestation contract
 * 4. SETTLE - Transfer XLM through the native Stellar Asset Contract so the
 *             transaction emits a contract event
 *
 * By default it generates throwaway keypairs and funds them through Friendbot,
 * so no secrets are required. Each transaction hash is written to
 * examples/out/hashes.txt in a form accepted by:
 *
 *   focus capture tx --batch examples/out/hashes.txt --out examples/testdata/lifecycle
 *
 * Run: npm run dev (after npm install)
 */

import { mkdir, writeFile } from "node:fs/promises";
import { join, resolve } from "node:path";
import {
  Account,
  Address,
  Asset,
  BASE_FEE,
  Claimant,
  Contract,
  Keypair,
  Networks,
  Operation,
  Transaction,
  TransactionBuilder,
  getClaimableBalanceIdFromResult,
  nativeToScVal,
  rpc,
  scValToNative,
  xdr,
} from "@stellar/stellar-sdk";

/* ============================================================================
 * CONFIGURATION
 * ============================================================================ */

const RPC_URL = process.env["RPC_URL"] || "https://soroban-testnet.stellar.org";
const FRIENDBOT_URL = process.env["FRIENDBOT_URL"] || "https://friendbot.stellar.org";
const NETWORK_PASSPHRASE = Networks.TESTNET;
const ATTESTATION_CONTRACT_ID = process.env["ATTESTATION_CONTRACT_ID"]?.trim() || "";

const FUND_AMOUNT_XLM = "10";
const FUND_AMOUNT_STROOPS = 10_0000000n;
const SETTLE_AMOUNT_STROOPS = 1_0000000n;

const server = new rpc.Server(RPC_URL, { allowHttp: true });

/* ============================================================================
 * UTILITIES
 * ============================================================================ */

interface Signer {
  keypair: Keypair;
  generated: boolean;
}

async function resolveSigner(envName: string, label: string): Promise<Signer> {
  const secret = process.env[envName]?.trim();
  if (secret) {
    const keypair = Keypair.fromSecret(secret);
    await server.getAccount(keypair.publicKey());
    return { keypair, generated: false };
  }

  const keypair = Keypair.random();
  await server.fundAddress(keypair.publicKey(), FRIENDBOT_URL);
  console.log(`   ${label} generated and funded via Friendbot: ${keypair.publicKey()}`);
  return { keypair, generated: true };
}

function contractEventsFromMeta(meta: xdr.TransactionMeta): xdr.ContractEvent[] {
  switch (meta.type) {
    case "v3":
      return meta.v3.sorobanMeta ? meta.v3.sorobanMeta.events : [];
    case "v4": {
      const events: xdr.ContractEvent[] = [];
      for (const op of meta.v4.operations) {
        events.push(...op.events);
      }
      return events;
    }
    default:
      return [];
  }
}

async function waitForTx(hash: string): Promise<rpc.Api.GetSuccessfulTransactionResponse> {
  for (let attempts = 0; attempts < 40; attempts++) {
    const status = await server.getTransaction(hash);
    if (status.status === rpc.Api.GetTransactionStatus.SUCCESS) {
      return status;
    }
    if (status.status === rpc.Api.GetTransactionStatus.FAILED) {
      throw new Error(
        `Transaction failed: ${hash}\n${JSON.stringify(status.resultXdr.toJson())}`
      );
    }
    await new Promise((resolveDelay) => setTimeout(resolveDelay, 2000));
  }
  throw new Error(`Transaction confirmation timeout: ${hash}`);
}

async function sendSignedTransaction(
  tx: Transaction,
  signers: Keypair[],
  label: string
): Promise<{ hash: string; response: rpc.Api.GetSuccessfulTransactionResponse }> {
  tx.sign(...signers);
  const sent = await server.sendTransaction(tx);
  if (sent.status === "ERROR") {
    throw new Error(`${label} rejected (${sent.status}): ${sent.hash}`);
  }
  const response = await waitForTx(sent.hash);
  return { hash: sent.hash, response };
}

async function submitClassic(
  tx: Transaction,
  signers: Keypair[],
  label: string
): Promise<{ hash: string; response: rpc.Api.GetSuccessfulTransactionResponse }> {
  return sendSignedTransaction(tx, signers, label);
}

async function submitSoroban(
  tx: Transaction,
  signers: Keypair[],
  label: string
): Promise<{ hash: string; response: rpc.Api.GetSuccessfulTransactionResponse }> {
  const prepared = await server.prepareTransaction(tx);
  return sendSignedTransaction(prepared, signers, label);
}

function logStep(step: string, detail: string) {
  console.log(`\n🔹 ${step}`);
  console.log(`   ${detail}`);
}

function logSuccess(step: string, hash: string) {
  console.log(`   ✅ ${step} confirmed: ${hash}`);
}

function logContractEvents(response: rpc.Api.GetSuccessfulTransactionResponse) {
  const events = contractEventsFromMeta(response.resultMetaXdr);
  console.log(`   Contract events emitted: ${events.length}`);
  for (const event of events) {
    if (event.type.name !== "contract") continue;
    const body = event.body.v0;
    if (!body) continue;
    const topics = body.topics.map((topic) => {
      try {
        return scValToNative(topic);
      } catch {
        return topic.toXdr("base64");
      }
    });
    console.log(`     topics: ${JSON.stringify(topics)}`);
  }
}

function buildTransaction(
  account: Account,
  operation: ReturnType<typeof Operation.createClaimableBalance>,
  fee: string = BASE_FEE
): Transaction {
  return new TransactionBuilder(account, {
    fee,
    networkPassphrase: NETWORK_PASSPHRASE,
  })
    .addOperation(operation)
    .setTimeout(300)
    .build();
}

/* ============================================================================
 * STEP 1: FUND - Create a Claimable Balance
 * ============================================================================ */

async function step1Fund(funder: Signer, claimant: Keypair): Promise<{ balanceId: string; txHash: string }> {
  logStep("STEP 1: FUND", "Creating claimable balance...");

  const funderAccount = await server.getAccount(funder.keypair.publicKey());

  const claimantEntry = new Claimant(claimant.publicKey(), Claimant.predicateUnconditional());
  const reclaimTime = Math.floor(Date.now() / 1000) + 86400;
  const reclaimEntry = new Claimant(
    funder.keypair.publicKey(),
    Claimant.predicateNot(Claimant.predicateBeforeAbsoluteTime(reclaimTime.toString()))
  );

  const tx = buildTransaction(
    funderAccount,
    Operation.createClaimableBalance({
      asset: Asset.native(),
      amount: FUND_AMOUNT_XLM,
      claimants: [claimantEntry, reclaimEntry],
    })
  );

  const { hash, response } = await submitClassic(tx, [funder.keypair], "FUND");
  const balanceId = getClaimableBalanceIdFromResult(response.resultXdr, 0);

  logSuccess("FUND", hash);
  console.log(`   Balance ID: ${balanceId}`);
  console.log(`   Amount: ${FUND_AMOUNT_XLM} XLM`);
  console.log(
    `   Claimants: ${claimant.publicKey()} (immediate), ${funder.keypair.publicKey()} (after 24h)`
  );

  return { balanceId, txHash: hash };
}

/* ============================================================================
 * STEP 2: CLAIM - Claim the Balance
 * ============================================================================ */

async function step2Claim(claimant: Signer, balanceId: string): Promise<string> {
  logStep("STEP 2: CLAIM", "Claiming the balance...");

  const claimantAccount = await server.getAccount(claimant.keypair.publicKey());
  const tx = buildTransaction(
    claimantAccount,
    Operation.claimClaimableBalance({ balanceId })
  );

  const { hash } = await submitClassic(tx, [claimant.keypair], "CLAIM");
  logSuccess("CLAIM", hash);
  console.log(`   Claimed by: ${claimant.keypair.publicKey()}`);
  console.log(`   Balance ID: ${balanceId}`);
  return hash;
}

/* ============================================================================
 * STEP 3: ATTEST - Record the Claim on a Soroban Contract (optional)
 * ============================================================================ */

async function step3Attest(attestor: Signer | null, claimTxHash: string): Promise<string | null> {
  if (!ATTESTATION_CONTRACT_ID || !attestor) {
    logStep("STEP 3: ATTEST", "Skipped - no ATTESTATION_CONTRACT_ID configured");
    return null;
  }

  logStep("STEP 3: ATTEST", "Recording claim on Soroban contract...");

  const attestorAccount = await server.getAccount(attestor.keypair.publicKey());
  const contract = new Contract(ATTESTATION_CONTRACT_ID);
  const tx = new TransactionBuilder(attestorAccount, {
    fee: "1000000",
    networkPassphrase: NETWORK_PASSPHRASE,
  })
    .addOperation(
      contract.call(
        "attest",
        Address.fromString(attestor.keypair.publicKey()).toScVal(),
        nativeToScVal(Buffer.from(claimTxHash, "hex"), { type: "bytes" })
      )
    )
    .setTimeout(300)
    .build();

  const { hash, response } = await submitSoroban(tx, [attestor.keypair], "ATTEST");
  logSuccess("ATTEST", hash);
  console.log(`   Contract: ${ATTESTATION_CONTRACT_ID}`);
  console.log(`   Attested claim: ${claimTxHash}`);
  logContractEvents(response);
  return hash;
}

/* ============================================================================
 * STEP 4: SETTLE - Transfer via the Native Stellar Asset Contract
 * ============================================================================ */

async function step4Settle(funder: Signer, claimant: Keypair): Promise<string> {
  logStep("STEP 4: SETTLE", "Transferring XLM through the native asset contract...");

  const funderAccount = await server.getAccount(funder.keypair.publicKey());
  const nativeContractId = Asset.native().contractId(NETWORK_PASSPHRASE);
  const contract = new Contract(nativeContractId);

  const tx = new TransactionBuilder(funderAccount, {
    fee: "1000000",
    networkPassphrase: NETWORK_PASSPHRASE,
  })
    .addOperation(
      contract.call(
        "transfer",
        Address.fromString(funder.keypair.publicKey()).toScVal(),
        Address.fromString(claimant.publicKey()).toScVal(),
        nativeToScVal(SETTLE_AMOUNT_STROOPS, { type: "i128" })
      )
    )
    .setTimeout(300)
    .build();

  const { hash, response } = await submitSoroban(tx, [funder.keypair], "SETTLE");
  logSuccess("SETTLE", hash);
  console.log(`   Native asset contract: ${nativeContractId}`);
  console.log(`   Amount: ${SETTLE_AMOUNT_STROOPS} stroops`);
  logContractEvents(response);
  return hash;
}

/* ============================================================================
 * MAIN - Run Full Lifecycle
 * ============================================================================ */

async function writeHashes(hashes: Record<string, string>): Promise<string> {
  const outDir = resolve(process.cwd(), "out");
  await mkdir(outDir, { recursive: true });
  const path = join(outDir, "hashes.txt");
  const lines = [
    "# stellar-focus lifecycle transaction hashes (prefix hash)",
    ...Object.entries(hashes).map(([step, hash]) => `${step} ${hash}`),
  ];
  await writeFile(path, `${lines.join("\n")}\n`, "utf8");
  return path;
}

async function main() {
  console.log("╔══════════════════════════════════════════════════════════════╗");
  console.log("║     Stellar Full Lifecycle Example (Testnet)                 ║");
  console.log("║     Fund → Claim → Attest (optional) → Settle                ║");
  console.log("╚══════════════════════════════════════════════════════════════╝");

  const funder = await resolveSigner("FUNDER_SECRET", "Funder");
  const claimant = await resolveSigner("CLAIMANT_SECRET", "Claimant");
  const attestor =
    ATTESTATION_CONTRACT_ID
      ? await resolveSigner("ATTESTOR_SECRET", "Attestor")
      : null;

  console.log("\n📋 Configuration:");
  console.log(`   Funder:    ${funder.keypair.publicKey()}${funder.generated ? " (throwaway)" : ""}`);
  console.log(`   Claimant:  ${claimant.keypair.publicKey()}${claimant.generated ? " (throwaway)" : ""}`);
  console.log(
    `   Attestor:  ${attestor ? `${attestor.keypair.publicKey()}${attestor.generated ? " (throwaway)" : ""}` : "not configured"}`
  );
  console.log(`   RPC:       ${RPC_URL}`);
  console.log(`   Friendbot: ${FRIENDBOT_URL}`);
  console.log(`   Contract:  ${ATTESTATION_CONTRACT_ID || "not configured (native SAC settle)"}`);

  const hashes: Record<string, string> = {};

  try {
    const fundResult = await step1Fund(funder, claimant.keypair);
    hashes["fund"] = fundResult.txHash;

    const claimHash = await step2Claim(claimant, fundResult.balanceId);
    hashes["claim"] = claimHash;

    const attestHash = await step3Attest(attestor, claimHash);
    if (attestHash) hashes["attest"] = attestHash;

    const settleHash = await step4Settle(funder, claimant.keypair);
    hashes["settle"] = settleHash;

    const hashesPath = await writeHashes(hashes);

    console.log("\n╔══════════════════════════════════════════════════════════════╗");
    console.log("║                    LIFECYCLE COMPLETE                         ║");
    console.log("╚══════════════════════════════════════════════════════════════╝");
    console.log("\n📝 Transaction Hashes:");
    Object.entries(hashes).forEach(([step, hash]) => {
      console.log(`   ${step.toUpperCase()}: ${hash}`);
    });
    console.log(`\n   Saved to: ${hashesPath}`);
    console.log("\n   Capture fixtures with:");
    console.log(`   focus capture tx --batch ${hashesPath} --out examples/testdata/lifecycle`);

    console.log("\n🔗 View on Stellar Expert:");
    Object.entries(hashes).forEach(([step, hash]) => {
      console.log(`   ${step}: https://stellar.expert/explorer/testnet/tx/${hash}`);
    });
  } catch (error) {
    console.error("\n❌ Lifecycle failed:", error);
    process.exit(1);
  }
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
