// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @title TusdcPayload
/// @notice tUSDC transfer payload: abi.encode(uint8 recipientLength, bytes32 recipient,
/// uint256 amount, uint256 fee), 128 bytes (SPEC §8.2). The recipient's bytes are
/// left-aligned and zero-padded on the right.
library TusdcPayload {
    uint256 internal constant LENGTH = 128;
    uint256 internal constant FEE_CAP_DIVISOR = 100; // fee <= amount / 100

    struct Transfer {
        uint8 recipientLength;
        bytes32 recipient;
        uint256 amount;
        uint256 fee;
    }

    error BadPayload();
    error BadAmount();
    error FeeTooHigh();
    error BadRecipient();

    function encode(Transfer memory t) internal pure returns (bytes memory) {
        return abi.encode(t.recipientLength, t.recipient, t.amount, t.fee);
    }

    function decode(bytes calldata payload) internal pure returns (Transfer memory t) {
        if (payload.length != LENGTH) revert BadPayload();
        // abi.decode reverts on a recipientLength word wider than uint8.
        (t.recipientLength, t.recipient, t.amount, t.fee) =
            abi.decode(payload, (uint8, bytes32, uint256, uint256));
    }

    /// @notice Bounds shared by both directions.
    function checkBounds(Transfer memory t) internal pure {
        if (t.amount == 0 || t.amount > type(uint128).max) revert BadAmount();
        if (t.fee > t.amount / FEE_CAP_DIVISOR) revert FeeTooHigh();
        if (t.recipientLength != 20 && t.recipientLength != 32) revert BadRecipient();
        if (t.recipientLength == 20 && uint256(t.recipient) << 160 != 0) revert BadRecipient();
        if (t.recipient == bytes32(0)) revert BadRecipient();
    }

    /// @notice The recipient as an EVM address; reverts unless it is a non-zero 20-byte one.
    function evmRecipient(Transfer memory t) internal pure returns (address) {
        if (t.recipientLength != 20) revert BadRecipient();
        return address(bytes20(t.recipient));
    }
}
