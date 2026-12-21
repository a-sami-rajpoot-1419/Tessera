// SPDX-License-Identifier: Apache-2.0
pragma solidity 0.8.24;

/// @notice A destination application. Called only by the Inbox, after the message has been
/// proven and marked executed.
interface IApp {
    /// @param srcDomain Source chain domain.
    /// @param srcApp Sending application on the source chain.
    /// @param payload Application data.
    /// @param executor The account that called the Inbox; receives the message fee.
    function onMessage(bytes32 srcDomain, bytes32 srcApp, bytes calldata payload, address executor)
        external;
}
