import unittest

from app.uuid7 import uuid7


class Uuid7Test(unittest.TestCase):
    def test_version_and_variant(self):
        u = uuid7()
        self.assertEqual(u.version, 7)
        self.assertEqual(u.variant, "specified in RFC 4122")

    def test_timestamp_in_first_48_bits(self):
        ms = 1_732_924_800_000
        self.assertEqual(uuid7(ms).int >> 80, ms)

    def test_sorts_by_time(self):
        self.assertLess(str(uuid7(1_000)), str(uuid7(2_000)))


if __name__ == "__main__":
    unittest.main()
