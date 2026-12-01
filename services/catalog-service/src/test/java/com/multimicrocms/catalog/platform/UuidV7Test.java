package com.multimicrocms.catalog.platform;

import static org.junit.jupiter.api.Assertions.assertEquals;
import static org.junit.jupiter.api.Assertions.assertTrue;

import java.util.UUID;
import org.junit.jupiter.api.Test;

class UuidV7Test {
    @Test
    void hasVersion7AndRfcVariant() {
        UUID id = UuidV7.next();
        assertEquals(7, id.version());
        assertEquals(2, id.variant());
    }

    @Test
    void encodesTimestampInFirst48Bits() {
        long ms = 1_732_924_800_000L;
        assertEquals(ms, UuidV7.at(ms).getMostSignificantBits() >>> 16);
    }

    @Test
    void sortsByTime() {
        assertTrue(UuidV7.at(1_000L).toString().compareTo(UuidV7.at(2_000L).toString()) < 0);
    }
}
