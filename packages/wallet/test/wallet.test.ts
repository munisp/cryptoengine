import assert from "node:assert/strict";
import test from "node:test";
import { BIP32Factory } from "bip32";
import { mnemonicToSeedSync } from "@scure/bip39";
import * as bitcoin from "bitcoinjs-lib";
import { Buffer } from "buffer";
import { decode, encodeForSigning } from "ripple-binary-codec";
import { verify } from "ripple-keypairs";
import * as secp256k1 from "@bitcoinerlab/secp256k1";
import { signUtxoTransaction, signXrpTransaction, vaultAddresses } from "../src/index.js";

const phrase = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about";
const bip32 = BIP32Factory(secp256k1);

test("derives the BIP-84 reference address and all six networks", () => {
  const addresses = vaultAddresses(phrase);
  assert.equal(addresses.bitcoin, "bc1qcr8te4kr609gcawutmrza0j4xv80jy8z306fyu");
  assert.match(addresses.litecoin, /^ltc1/);
  assert.match(addresses.xrp, /^r/);
  assert.equal(addresses.ethereum, "0x9858EfFD232B4033E47d90003D41EC34EcaEda94");
  assert.ok(addresses.solana.length >= 32);
  assert.match(addresses.tron, /^T/);
});

test("signs and finalizes a native-SegWit Bitcoin PSBT", () => {
  const key = bip32.fromSeed(mnemonicToSeedSync(phrase)).derivePath("m/84'/0'/0'/0/0");
  const payment = bitcoin.payments.p2wpkh({ pubkey: key.publicKey, network: bitcoin.networks.bitcoin });
  assert.ok(payment.address && payment.output);
  const psbt = new bitcoin.Psbt({ network: bitcoin.networks.bitcoin });
  psbt.addInput({ hash: "11".repeat(32), index: 0, witnessUtxo: { script: payment.output, value: 100_000n } });
  psbt.addOutput({ address: payment.address, value: 90_000n });
  const signed = signUtxoTransaction(phrase, psbt.toBase64(), "bitcoin");
  const transaction = bitcoin.Transaction.fromHex(signed);
  assert.equal(transaction.ins.length, 1);
  assert.equal(transaction.ins[0]?.witness.length, 2);
});

test("signs and verifies a serialized XRP payment", () => {
  const addresses = vaultAddresses(phrase);
  const signedHex = signXrpTransaction(phrase, {
    TransactionType: "Payment",
    Destination: "rPT1Sjq2YGrBMTttX4GZHjKu9dyfzbpAYe",
    Amount: "1000000",
    Fee: "12",
    Sequence: 1,
    LastLedgerSequence: 100,
  });
  const signed = decode(signedHex) as Record<string, string>;
  assert.equal(signed.Account, addresses.xrp);
  assert.equal(signed.TransactionType, "Payment");
  assert.ok(signed.TxnSignature && signed.SigningPubKey);
  const unsigned = { ...signed };
  delete unsigned.TxnSignature;
  const digest = `53545800${encodeForSigning(unsigned)}`.toUpperCase();
  assert.ok(verify(digest, signed.TxnSignature, signed.SigningPubKey));
});
