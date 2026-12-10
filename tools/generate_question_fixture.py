"""Create or independently verify synthetic Ed25519/JCS test vectors.

Development dependencies: rfc8785==0.1.4 and cryptography==50.0.2.
Private keys exist only in process memory and are never exported.
"""
import argparse
import copy
import hashlib
import importlib.metadata
import json
from pathlib import Path
import sys

try:
    import rfc8785
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey, Ed25519PublicKey
    from cryptography.hazmat.primitives.serialization import Encoding, PublicFormat
except ImportError:
    raise SystemExit('Install the pinned development dependencies before running this tool.') from None


ALPHABET = '123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz'
ACTOR = 'https://author.example/actor'
KEY = ACTOR + '#ed25519'
PUBLIC = 'https://www.w3.org/ns/activitystreams#Public'
CONTEXT = ['https://www.w3.org/ns/activitystreams', 'https://w3id.org/security/data-integrity/v2']


def encode58(value):
    number = int.from_bytes(value, 'big')
    encoded = ''
    while number:
        number, digit = divmod(number, 58)
        encoded = ALPHABET[digit] + encoded
    return 'z' + '1' * (len(value) - len(value.lstrip(b'\0'))) + encoded


def decode58(value):
    if not value.startswith('z'):
        raise ValueError('Unsupported multibase')
    digits = value[1:]
    number = 0
    for char in digits:
        number = number * 58 + ALPHABET.index(char)
    return b'\0' * (len(digits) - len(digits.lstrip('1'))) + number.to_bytes((number.bit_length() + 7) // 8, 'big')


def signing_input(document):
    proof = {key: value for key, value in document['proof'].items() if key != 'proofValue'}
    proof['@context'] = document['@context']
    unsigned = {key: value for key, value in document.items() if key not in ('proof', 'signature')}
    config_hash = hashlib.sha256(rfc8785.dumps(proof)).digest()
    document_hash = hashlib.sha256(rfc8785.dumps(unsigned)).digest()
    return config_hash + document_hash


def write_json(path, data):
    with path.open('x', encoding='utf-8', newline='\n') as stream:
        stream.write(json.dumps(data, indent=2, ensure_ascii=False) + '\n')


def generate(destination):
    for package, expected in [('rfc8785', '0.1.4'), ('cryptography', '50.0.2')]:
        if importlib.metadata.version(package) != expected:
            raise ValueError('Generation requires the documented pinned development dependencies')
    if destination.exists() and any(destination.iterdir()):
        raise ValueError('Existing fixture output must not be overwritten')
    destination.mkdir(parents=True, exist_ok=True)
    key = Ed25519PrivateKey.generate()
    public_key = key.public_key().public_bytes(Encoding.Raw, PublicFormat.Raw)
    actor = {'id': ACTOR, 'assertionMethod': [{
        'id': KEY, 'type': 'Multikey', 'controller': ACTOR,
        'publicKeyMultibase': encode58(b'\xed\x01' + public_key),
    }]}
    question = {
        'id': 'https://author.example/question/fixture', 'type': 'Question',
        'attributedTo': ACTOR, 'to': [PUBLIC],
        'published': '2026-01-01T12:00:00Z', 'content': '<p>Choose café ☕</p>',
        'endTime': '2026-01-01T12:00:30Z',
        'oneOf': [
            {'type': 'Note', 'name': 'Choice 1', 'replies': {'type': 'Collection', 'totalItems': 0}},
            {'type': 'Note', 'name': 'Choice 2', 'replies': {'type': 'Collection', 'totalItems': 0}},
        ],
    }
    create = {'@context': CONTEXT, 'id': 'https://author.example/activity/question-create',
              'type': 'Create', 'actor': ACTOR, 'to': [PUBLIC], 'object': question}
    update = copy.deepcopy(create)
    update.update(id='https://author.example/activity/question-update', type='Update')
    update['object']['oneOf'][0]['replies']['totalItems'] = 2
    update['object']['oneOf'][1]['replies']['totalItems'] = 1
    update['object']['closed'] = update['object'].pop('endTime')
    voters = copy.deepcopy(create)
    voters['id'] = 'https://author.example/activity/reject-envelope-voters'
    voters['voters'] = ['https://voter.example/actor']
    nested = copy.deepcopy(create)
    nested['id'] = 'https://author.example/activity/reject-nested-ballot'
    nested['object']['replies'] = {'type': 'Collection', 'items': [{
        'type': 'Note', 'name': 'Choice 1', 'attributedTo': 'https://voter.example/actor',
        'to': [ACTOR], 'inReplyTo': question['id'],
    }]}
    documents = {'create.json': create, 'update.json': update,
                 'reject-envelope-voters.json': voters, 'reject-nested-ballot.json': nested}
    records = []
    for name, document in documents.items():
        document['proof'] = {'type': 'DataIntegrityProof', 'cryptosuite': 'eddsa-jcs-2022',
                             'verificationMethod': KEY, 'proofPurpose': 'assertionMethod',
                             'created': '2026-01-01T12:01:00Z' if name == 'update.json' else '2026-01-01T12:00:00Z'}
        message = signing_input(document)
        document['proof']['proofValue'] = encode58(key.sign(message))
        key.public_key().verify(decode58(document['proof']['proofValue']), message)
        write_json(destination / name, document)
        records.append({'file': name, 'proof_config_sha256': message[:32].hex(),
                        'document_sha256': message[32:].hex(),
                        'sha256': hashlib.sha256((destination / name).read_bytes()).hexdigest()})
    write_json(destination / 'actor.json', actor)
    write_json(destination / 'manifest.json', {
        'purpose': 'Synthetic independent implementation vectors; not live server interoperability.',
        'generators': {'rfc8785': importlib.metadata.version('rfc8785'),
                       'cryptography': importlib.metadata.version('cryptography')},
        'private_key_stored': False, 'vectors': records,
    })
    verify(destination)


def verify(destination):
    actor = json.loads((destination / 'actor.json').read_text(encoding='utf-8'))
    if (actor['id'] != ACTOR or actor['assertionMethod'][0]['id'] != KEY
            or actor['assertionMethod'][0]['controller'] != ACTOR):
        raise ValueError('Unexpected fixture key ownership')
    public_key = decode58(actor['assertionMethod'][0]['publicKeyMultibase'])
    if public_key[:2] != b'\xed\x01' or len(public_key) != 34:
        raise ValueError('Invalid Ed25519 public key')
    key = Ed25519PublicKey.from_public_bytes(public_key[2:])
    manifest = json.loads((destination / 'manifest.json').read_text(encoding='utf-8'))
    expected_files = {'create.json', 'update.json', 'reject-envelope-voters.json', 'reject-nested-ballot.json'}
    if (len(manifest['vectors']) != 4
            or {record['file'] for record in manifest['vectors']} != expected_files):
        raise ValueError('Incomplete fixture manifest')
    for record in manifest['vectors']:
        name = record['file']
        if Path(name).name != name or name not in expected_files:
            raise ValueError('Unexpected fixture filename')
        body = (destination / name).read_bytes()
        if hashlib.sha256(body).hexdigest() != record['sha256']:
            raise ValueError('Fixture file checksum mismatch')
        document = json.loads(body)
        if document['actor'] != ACTOR or document['proof']['verificationMethod'] != KEY:
            raise ValueError('Unexpected fixture identity')
        message = signing_input(document)
        if message[:32].hex() != record['proof_config_sha256'] or message[32:].hex() != record['document_sha256']:
            raise ValueError('Independent canonical hash mismatch')
        key.verify(decode58(document['proof']['proofValue']), message)
    print('Independent RFC8785/Ed25519 verification: 4 vectors PASS')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--output', required=True, type=Path)
    parser.add_argument('--verify', action='store_true')
    arguments = parser.parse_args()
    try:
        if arguments.verify:
            verify(arguments.output)
        else:
            generate(arguments.output)
    except Exception as error:
        print('Fixture generation/verification failed: ' + type(error).__name__, file=sys.stderr)
        raise SystemExit(1) from None
