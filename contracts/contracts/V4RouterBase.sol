// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";

/// @notice Minimal V4 PoolManager interface the base needs for settlement.
interface IV4SettlePool {
    function sync(address currency) external;

    function settle() external payable returns (uint256 paid);
}

/// @title V4 Router Base
/// @notice Shared owner/admin and draft-era settlement logic for the V4 routers.
abstract contract V4RouterBase {
    IV4SettlePool public immutable poolManager;
    address public owner;

    int256 internal constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    constructor(address _poolManager) {
        poolManager = IV4SettlePool(_poolManager);
        owner = msg.sender;
    }

    function transferOwnership(address newOwner) external {
        require(msg.sender == owner, "only owner");
        require(newOwner != address(0), "zero address");
        owner = newOwner;
    }

    /// @notice Settle a currency debit (tokens we owe to PoolManager).
    /// @dev The draft-era Sepolia PoolManager's settle() measures its own token
    /// balance accumulated since the last sync(), so the owed amount must be
    /// transferred directly to the PoolManager after sync(). Router-held funds
    /// plus approve are invisible to it and unlock() reverts CurrencyNotSettled.
    function _settleCurrency(address currency, uint256 amount) internal {
        if (currency == address(0)) {
            poolManager.settle{value: amount}();
        } else {
            poolManager.sync(currency);
            bool ok = IERC20(currency).transferFrom(owner, address(poolManager), amount);
            require(ok, "transferFrom failed");
            poolManager.settle();
        }
    }

    /// @notice Allow owner to recover any tokens sent to this contract by mistake.
    function recoverTokens(address token, uint256 amount) external {
        require(msg.sender == owner, "only owner");
        if (token == address(0)) {
            (bool sent,) = owner.call{value: amount}("");
            require(sent, "ETH transfer failed");
        } else {
            bool ok = IERC20(token).transfer(owner, amount);
            require(ok, "token transfer failed");
        }
    }

    receive() external payable {}
}
