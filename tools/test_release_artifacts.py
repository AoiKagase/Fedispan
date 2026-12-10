import importlib.util
import unittest
import tempfile
from pathlib import Path


class ReleaseArtifactsTest(unittest.TestCase):
    def setUp(self):
        path = Path(__file__).with_name('release_artifacts.py')
        self.assertTrue(path.is_file(), 'release artifact tool is not implemented')
        spec = importlib.util.spec_from_file_location('release_artifacts', path)
        self.tool = importlib.util.module_from_spec(spec)
        spec.loader.exec_module(self.tool)

    def bom(self):
        return {
            'bomFormat': 'CycloneDX', 'specVersion': '1.6',
            'metadata': {'component': {'name': 'example.com/fedispan'}},
            'components': [
                {'name': 'example.com/dependency', 'version': 'v1.0.0',
                 'purl': 'pkg:golang/example.com/dependency@v1.0.0',
                 'evidence': {'licenses': [{'license': {'id': 'MIT'}}]}},
                {'name': 'stdlib', 'version': 'go1.27.5'},
            ],
        }

    def test_preserves_unasserted_license_evidence_and_unknowns(self):
        rows = self.tool.license_inventory(self.bom())
        self.assertEqual(rows[0]['detected_licenses'], ['MIT'])
        self.assertEqual(rows[1]['detected_licenses'], ['NOASSERTION'])
        self.assertEqual(rows[0]['license_concluded'], 'NOASSERTION')

    def test_public_urls_are_allowed_but_personal_paths_are_rejected(self):
        bom = self.bom()
        bom['$schema'] = 'https://cyclonedx.org/schema/bom-1.6.schema.json'
        self.tool.validate_bom(bom)
        bom['metadata']['properties'] = [
            {'name': 'local', 'value': chr(90) + ':' + chr(47) + 'Example/cache'}
        ]
        with self.assertRaises(ValueError):
            self.tool.validate_bom(bom)

    def test_credentials_are_rejected_without_repeating_the_value(self):
        bom = self.bom()
        bom['metadata']['properties'] = [
            {'name': 'accidental', 'value': 'ghp_' + 'x' * 36}
        ]
        with self.assertRaises(ValueError) as caught:
            self.tool.validate_bom(bom)
        self.assertNotIn('ghp_', str(caught.exception))

    def test_malformed_or_duplicate_components_fail_closed(self):
        bom = self.bom()
        bom['components'].append(bom['components'][0])
        with self.assertRaises(ValueError):
            self.tool.validate_bom(bom)
        bom = self.bom()
        bom['bomFormat'] = 'unknown'
        with self.assertRaises(ValueError):
            self.tool.validate_bom(bom)

    def test_existing_output_is_preserved(self):
        with tempfile.TemporaryDirectory(prefix='fedispan-test-') as temporary:
            output = Path(temporary)
            sentinel = output / 'existing.txt'
            sentinel.write_text('preserve', encoding='utf-8')
            with self.assertRaises(ValueError):
                self.tool.generate(output, output, ['linux'])
            self.assertEqual(sentinel.read_text(encoding='utf-8'), 'preserve')

    def test_absolute_posix_paths_and_url_credentials_are_rejected(self):
        for value in ['/tmp/example-cache', 'https://example:placeholder@example.invalid/']:
            with self.subTest(value_type='path' if value.startswith('/') else 'userinfo'):
                bom = self.bom()
                bom['metadata']['properties'] = [{'name': 'unexpected', 'value': value}]
                with self.assertRaises(ValueError):
                    self.tool.validate_bom(bom)


if __name__ == '__main__':
    unittest.main()
