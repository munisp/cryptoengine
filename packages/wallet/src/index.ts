import { base58check, base64, hex } from "@scure/base";
import { entropyToMnemonic, generateMnemonic as generate, mnemonicToSeedSync, validateMnemonic as validate } from "@scure/bip39";
import { wordlist } from "@scure/bip39/wordlists/english.js";
import { Keypair, Transaction, VersionedTransaction } from "@solana/web3.js";
import { Buffer } from "buffer";
import { derivePath } from "ed25519-hd-key";
import { HDNodeWallet, SigningKey, concat, dataSlice, getBytes, keccak256, sha256, type TransactionRequest } from "ethers";
import nacl from "tweetnacl";

export interface VaultAddresses {
  ethereum: string;
  solana: string;
  tron: string;
}

function normalizedPhrase(phrase: string) {
  const normalized = phrase.trim().toLowerCase().split(/\s+/).join(" ");
  if (!validate(normalized, wordlist)) throw new Error("The recovery phrase is not a valid BIP-39 mnemonic");
  return normalized;
}

export function createRecoveryPhrase(entropy?: Uint8Array) {
  if (entropy) {
    if (![16, 20, 24, 28, 32].includes(entropy.length)) throw new Error("Entropy must contain 16, 20, 24, 28, or 32 bytes");
    return entropyToMnemonic(entropy, wordlist);
  }
  return generate(wordlist, 128);
}

export function isRecoveryPhraseValid(phrase: string) {
  try { normalizedPhrase(phrase); return true; } catch { return false; }
}

function seed(phrase: string) {
  return mnemonicToSeedSync(normalizedPhrase(phrase));
}

function evm(phrase: string, account = 0) {
  if (!Number.isInteger(account) || account < 0) throw new Error("Account index must be a non-negative integer");
  return HDNodeWallet.fromPhrase(normalizedPhrase(phrase), undefined, `m/44'/60'/0'/0/${account}`);
}

function solana(phrase: string) {
  const derived = derivePath("m/44'/501'/0'/0'", hex.encode(seed(phrase))).key;
  return Keypair.fromSeed(derived);
}

function tron(phrase: string, account = 0) {
  const node = HDNodeWallet.fromPhrase(normalizedPhrase(phrase), undefined, `m/44'/195'/0'/0/${account}`);
  return { node, signingKey: new SigningKey(node.privateKey) };
}

export function vaultAddresses(phrase: string): VaultAddresses {
  const solanaKey = solana(phrase);
  const tronKey = tron(phrase);
  const publicKey = getBytes(SigningKey.computePublicKey(tronKey.node.privateKey, false)).slice(1);
  const body = getBytes(concat([new Uint8Array([0x41]), dataSlice(keccak256(publicKey), 12)]));
  return {
    ethereum: evm(phrase).address,
    solana: solanaKey.publicKey.toBase58(),
    tron: base58check((data) => getBytes(sha256(data))).encode(body),
  };
}

export async function signEvmTransaction(phrase: string, request: TransactionRequest, account = 0) {
  const wallet = evm(phrase, account);
  if (request.to && typeof request.to === "string" && request.to.toLowerCase() === wallet.address.toLowerCase()) {
    throw new Error("Destination cannot be the signing wallet itself in this sandbox flow");
  }
  return wallet.signTransaction(request);
}

export function signEvmDigest(phrase: string, digestHex: string, account = 0) {
  const wallet = evm(phrase, account);
  const signature = new SigningKey(wallet.privateKey).sign(digestHex);
  return signature.serialized;
}

export function signSolanaTransaction(phrase: string, serializedTransactionBase64: string) {
  const payload = base64.decode(serializedTransactionBase64);
  const keypair = solana(phrase);
  try {
    const transaction = VersionedTransaction.deserialize(payload);
    transaction.sign([keypair]);
    return base64.encode(transaction.serialize());
  } catch {
    const transaction = Transaction.from(payload);
    const signature = nacl.sign.detached(payload, keypair.secretKey);
    transaction.addSignature(keypair.publicKey, Buffer.from(signature));
    return base64.encode(new Uint8Array(transaction.serialize({ verifySignatures: false })));
  }
}

export function signTronTransaction(phrase: string, rawTransactionHex: string, account = 0) {
  const { signingKey } = tron(phrase, account);
  const digest = keccak256(getBytes(rawTransactionHex));
  const signature = signingKey.sign(digest);
  return hex.encode(getBytes(concat([getBytes(signature.r), getBytes(signature.s), new Uint8Array([signature.v])])));
}

export function signTronDigest(phrase: string, digestHex: string, account = 0) {
  const { signingKey } = tron(phrase, account);
  const signature = signingKey.sign(digestHex);
  return hex.encode(getBytes(concat([getBytes(signature.r), getBytes(signature.s), new Uint8Array([signature.v])])));
}
