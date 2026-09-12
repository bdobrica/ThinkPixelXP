import json
import pathlib
import unittest

ROOT = pathlib.Path(__file__).resolve().parents[1]


class EventTransportContracts(unittest.TestCase):
    def test_original_envelope_is_the_only_ingestion_payload(self):
        path = ROOT / "contracts/events/v1/openapi.json"
        api = json.loads(path.read_text())
        self.assertEqual(api["openapi"], "3.1.0")
        self.assertEqual(api["info"]["version"], "1.0.0")
        self.assertEqual(api["security"], [{"bearerAuth": []}])
        operation = api["paths"]["/v1/events"]["post"]
        ref = operation["requestBody"]["content"]["application/json"]["schema"]["$ref"]
        source, fragment = ref.split("#")
        schema = json.loads((path.parent / source).read_text())
        self.assertEqual(schema["$id"], "urn:thinkpixel:xp:contracts:1.0.0")
        for part in fragment.lstrip("/").split("/"):
            schema = schema[part]
        self.assertIn("event_id", schema["required"])
        self.assertEqual(set(operation["responses"]), {"202", "400", "401", "403", "409", "413", "415", "503"})


if __name__ == "__main__":
    unittest.main()
