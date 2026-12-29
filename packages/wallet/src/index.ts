import { base58check, base64, hex } from "@scure/base";
import { entropyToMnemonic, generateMnemonic as generate, mnemonicToSeedSync, validateMnemonic as validate } from "@scure/bip39";
import { wordlist } from "@scure/bip39/wordlists/english.js";
import { Keypair, Transaction, VersionedTransaction } from "@solana/web3.js";
import { BIP32Factory, type BIP32Interface } from "bip32";
import * as bitcoin from "bitcoinjs-lib";
import { Buffer } from "buffer";
import { derivePath } from "ed25519-hd-key";
import { HDNodeWallet, SigningKey, concat, dataSlice, getBytes, keccak256, sha256, type TransactionRequest } from "ethers";
import { encode, encodeForSigning } from "ripple-binary-codec";
import { deriveAddress as deriveXrpAddress, sign as signXrpDigest, verify as verifyXrpSignature } from "ripple-keypairs";
import * as secp256k1 from "@bitcoinerlab/secp256k1";
import nacl from "tweetnacl";

const bip32 = BIP32Factory(secp256k1);
const litecoinNetwork: bitcoin.networks.Network = {
  messagePrefix: "\x19Litecoin Signed Message:\n",
  bech32: "ltc",
  bip32: { public: 0x019da462, private: 0x019d9cfe },
  pubKeyHash: 0x30,
  scriptHash: 0x32,
  wif: 0xb0,
};

export type UtxoNetwork = "bitcoin" | "litecoin";
export interface VaultAddresses {
  bitcoin: string;
  ethereum: string;
  litecoin: string;
  solana: string;
  tron: string;
  xrp: string;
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

function accountIndex(account: number) {
  if (!Number.isInteger(account) || account < 0) throw new Error("Account index must be a non-negative integer");
  return account;
}

function utxo(phrase: string, network: UtxoNetwork, account = 0): BIP32Interface {
  const coinType = network === "bitcoin" ? 0 : 2;
  return bip32.fromSeed(seed(phrase)).derivePath(`m/84'/${coinType}'/0'/0/${accountIndex(account)}`);
}

function xrp(phrase: string, account = 0) {
  const node = bip32.fromSeed(seed(phrase)).derivePath(`m/44'/144'/0'/0/${accountIndex(account)}`);
  if (!node.privateKey) throw new Error("Could not derive the XRP signing key");
  const privateKey = `00${Buffer.from(node.privateKey).toString("hex")}`.toUpperCase();
  const publicKey = Buffer.from(node.publicKey).toString("hex").toUpperCase();
  return { privateKey, publicKey, address: deriveXrpAddress(publicKey) };
}

export function vaultAddresses(phrase: string): VaultAddresses {
  const solanaKey = solana(phrase);
  const tronKey = tron(phrase);
  const bitcoinKey = utxo(phrase, "bitcoin");
  const litecoinKey = utxo(phrase, "litecoin");
  const publicKey = getBytes(SigningKey.computePublicKey(tronKey.node.privateKey, false)).slice(1);
  const body = getBytes(concat([new Uint8Array([0x41]), dataSlice(keccak256(publicKey), 12)]));
  const bitcoinAddress = bitcoin.payments.p2wpkh({ pubkey: bitcoinKey.publicKey, network: bitcoin.networks.bitcoin }).address;
  const litecoinAddress = bitcoin.payments.p2wpkh({ pubkey: litecoinKey.publicKey, network: litecoinNetwork }).address;
  if (!bitcoinAddress || !litecoinAddress) throw new Error("Could not derive native SegWit addresses");
  return {
    bitcoin: bitcoinAddress,
    ethereum: evm(phrase).address,
    litecoin: litecoinAddress,
    solana: solanaKey.publicKey.toBase58(),
    tron: base58check((data) => getBytes(sha256(data))).encode(body),
    xrp: xrp(phrase).address,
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

/**
 * Signs every input controlled by the account's native-SegWit child key and
 * returns raw transaction hexadecimal. The PSBT must contain valid UTXO data;
 * this function never contacts a node or sends key material anywhere.
 */
export function signUtxoTransaction(phrase: string, psbtBase64: string, network: UtxoNetwork, account = 0) {
  const key = utxo(phrase, network, account);
  const chain = network === "bitcoin" ? bitcoin.networks.bitcoin : litecoinNetwork;
  let psbt: bitcoin.Psbt;
  try {
    psbt = bitcoin.Psbt.fromBase64(psbtBase64.trim(), { network: chain });
  } catch {
    throw new Error("Enter a valid partially signed Bitcoin transaction in base64 format");
  }
  const publicKey = Buffer.from(key.publicKey);
  let signedInputs = 0;
  for (let index = 0; index < psbt.inputCount; index += 1) {
    const input = psbt.data.inputs[index];
    if (!input) continue;
    const walletOutput = bitcoin.payments.p2wpkh({ pubkey: key.publicKey, network: chain }).output;
    const belongsToWallet = input.bip32Derivation?.some((item) => Buffer.from(item.pubkey).equals(publicKey))
      || Boolean(input.witnessUtxo && walletOutput && Buffer.from(walletOutput).equals(Buffer.from(input.witnessUtxo.script)));
    if (!belongsToWallet) continue;
    psbt.signInput(index, key);
    psbt.finalizeInput(index);
    signedInputs += 1;
  }
  if (signedInputs === 0) throw new Error("The PSBT contains no inputs controlled by this wallet account");
  if (signedInputs !== psbt.inputCount) throw new Error("All transaction inputs must belong to this wallet before broadcasting");
  try {
    return psbt.extractTransaction().toHex();
  } catch {
    throw new Error("The signed transaction is incomplete or invalid");
  }
}

/** Signs an XRP Ledger transaction locally using BIP-44 coin type 144. */
export function signXrpTransaction(phrase: string, transaction: Record<string, unknown>, account = 0) {
  const key = xrp(phrase, account);
  const unsigned: Record<string, unknown> = { ...transaction, SigningPubKey: key.publicKey };
  delete unsigned.TxnSignature;
  if (unsigned.Account && unsigned.Account !== key.address) throw new Error("Transaction Account does not match the unlocked XRP wallet");
  unsigned.Account = key.address;
  for (const field of ["TransactionType", "Fee", "Sequence"]) {
    if (unsigned[field] === undefined || unsigned[field] === null || unsigned[field] === "") {
      throw new Error(`XRP transaction ${field} is required`);
    }
  }
  let signingPayload: string;
  try {
    signingPayload = `53545800${encodeForSigning(unsigned)}`.toUpperCase();
  } catch {
    throw new Error("The XRP transaction fields are invalid or incomplete");
  }
  const signature = signXrpDigest(signingPayload, key.privateKey);
  if (!verifyXrpSignature(signingPayload, signature, key.publicKey)) throw new Error("XRP signature verification failed");
  return encode({ ...unsigned, TxnSignature: signature }).toUpperCase();
}
