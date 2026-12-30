package fr.cyclooo.opendeezer.ui.screens

import fr.cyclooo.opendeezer.R
import fr.cyclooo.opendeezer.engine.ConnectDevice
import fr.cyclooo.opendeezer.player.PlayerState
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ConnectTest {

    private val player = ConnectDevice("desk", "https://desk.example.ts.net:8443", "", "", tailnet = true)

    @Test
    fun aPlayerSaysWhatStandsBetweenItAndTheListener() {
        assertEquals(R.string.connect_tailnet_needs_code, tailnetState(player))
        assertEquals(R.string.connect_tailnet_paired, tailnetState(player.copy(paired = true)))
        assertEquals(R.string.connect_tailnet_unreachable, tailnetState(player.copy(reachable = false, paired = true)))
    }

    @Test
    fun theCodeIsAskedForWhereItIsShown() {
        assertEquals(R.string.connect_tailnet_pairing_body, pairingText(player.addr, false))
        assertEquals(R.string.connect_tailnet_pairing_failed, pairingText(player.addr, true))
        assertEquals(R.string.connect_pairing_body, pairingText("192.168.1.20:7654", false))
        assertEquals(R.string.connect_pairing_failed, pairingText("192.168.1.20:7654", true))
    }

    @Test
    fun nextAndPreviousReachAPlayerWithNothingQueuedHere() {
        assertFalse(PlayerState().hasNext || PlayerState().hasPrev)
        val there = PlayerState(connectedDevice = player.addr, ownMusic = true)
        assertTrue(there.hasNext && there.hasPrev)
    }
}
