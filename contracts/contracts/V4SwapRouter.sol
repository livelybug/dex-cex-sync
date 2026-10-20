// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";

/// @notice Minimal V4 PoolManager interface for swaps.
interface IV4PoolManager {
    struct PoolKey {
        address currency0;
        address currency1;
        uint24 fee;
        int24 tickSpacing;
        address hooks;
    }

    struct SwapParams {
        bool zeroForOne;
        int256 amountSpecified;
        uint160 sqrtPriceLimitX96;
    }

    function unlock(bytes calldata data) external returns (bytes memory);

    function swap(
        PoolKey calldata key,
        SwapParams calldata params,
        bytes calldata hookData
    ) external returns (int256 delta);

    function sync(address currency) external;

    function settle() external payable returns (uint256 paid);

    function take(address currency, address to, uint256 amount) external;
}

/// @title V4 Swap Router
/// @notice Executes swaps on V4 PoolManager via the unlock/settle/take callback pattern.
contract V4SwapRouter {
    IV4PoolManager public immutable poolManager;
    address public owner;

    int256 private constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    /// @notice Emitted after a successful swap.
    /// @notice The delta field is the packed draft-era BalanceDelta: upper 128 bits = amount0,
    /// lower 128 bits = amount1, each a signed int128 (negative = owed by the owner, positive = received).
    event SwapExecuted(
        address indexed currency0,
        address indexed currency1,
        uint24 fee,
        int24 tickSpacing,
        bool zeroForOne,
        int256 amountSpecified,
        uint160 sqrtPriceLimitX96,
        uint256 amountOutMinimum,
        int256 delta
    );

    constructor(address _poolManager) {
        poolManager = IV4PoolManager(_poolManager);
        owner = msg.sender;
    }

    function transferOwnership(address newOwner) external {
        require(msg.sender == owner, "only owner");
        require(newOwner != address(0), "zero address");
        owner = newOwner;
    }

    /// @notice Execute a swap on V4 PoolManager. Only owner (Keeper) can call.
    /// @param key The pool key
    /// @param zeroForOne Direction of swap: true = currency0→currency1, false = currency1→currency0
    /// @param amountSpecified Swap amount: NEGATIVE = exact-input (amount to spend), POSITIVE = exact-output (amount to receive) — inverted vs upstream V4; matches the draft-era Sepolia PoolManager
    /// @param sqrtPriceLimitX96 The price limit for the swap
    /// @param amountOutMinimum Minimum output amount (slippage protection). 0 = no protection.
    /// @return delta Packed draft-era BalanceDelta: upper 128 bits = amount0, lower 128 bits = amount1,
    /// each a signed int128 (negative = owed by the owner, positive = received)
    function executeSwap(
        IV4PoolManager.PoolKey calldata key,
        bool zeroForOne,
        int256 amountSpecified,
        uint160 sqrtPriceLimitX96,
        uint256 amountOutMinimum
    ) external returns (int256 delta) {
        require(msg.sender == owner, "only owner");

        bytes memory data = abi.encode(key, zeroForOne, amountSpecified, sqrtPriceLimitX96, amountOutMinimum);
        delta = abi.decode(poolManager.unlock(data), (int256));
    }

    /// @notice Called by PoolManager during unlock.
    function unlockCallback(bytes calldata data) external returns (bytes memory) {
        require(msg.sender == address(poolManager), "not poolManager");

        (
            IV4PoolManager.PoolKey memory key,
            bool zeroForOne,
            int256 amountSpecified,
            uint160 sqrtPriceLimitX96,
            uint256 amountOutMinimum
        ) = abi.decode(data, (IV4PoolManager.PoolKey, bool, int256, uint160, uint256));

        IV4PoolManager.SwapParams memory params = IV4PoolManager.SwapParams({
            zeroForOne: zeroForOne,
            amountSpecified: amountSpecified,
            sqrtPriceLimitX96: sqrtPriceLimitX96
        });

        int256 delta = poolManager.swap(key, params, "");

        // Unpack BalanceDelta: upper 128 bits = amount0, lower 128 bits = amount1
        // amount0 and amount1 are signed: negative = user owes (debit), positive = user receives (credit)
        int128 amount0 = int128(delta >> 128);
        int128 amount1 = int128(delta & INT128_MASK);

        // Slippage check: the output must meet the minimum
        if (amountOutMinimum > 0) {
            if (zeroForOne) {
                // We're selling currency0, receiving currency1
                // amount1 is positive (credit) — this is our output
                require(uint128(amount1) >= amountOutMinimum, "insufficient output");
            } else {
                // We're selling currency1, receiving currency0
                // amount0 is positive (credit) — this is our output
                require(uint128(amount0) >= amountOutMinimum, "insufficient output");
            }
        }

        // Settle debits (negative amounts) and take credits (positive amounts).
        // For a standard exactInput swap:
        //   zeroForOne=true: we owe currency0 (amount0<0), we receive currency1 (amount1>0)
        //   zeroForOne=false: we owe currency1 (amount1<0), we receive currency0 (amount0>0)

        if (amount0 < 0) {
            // We owe currency0 to the pool
            _settleCurrency(key.currency0, uint128(-amount0));
        } else if (amount0 > 0) {
            // We receive currency0 from the pool
            poolManager.take(key.currency0, owner, uint128(amount0));
        }

        if (amount1 < 0) {
            // We owe currency1 to the pool
            _settleCurrency(key.currency1, uint128(-amount1));
        } else if (amount1 > 0) {
            // We receive currency1 from the pool
            poolManager.take(key.currency1, owner, uint128(amount1));
        }

        emit SwapExecuted(
            key.currency0,
            key.currency1,
            key.fee,
            key.tickSpacing,
            zeroForOne,
            amountSpecified,
            sqrtPriceLimitX96,
            amountOutMinimum,
            delta
        );

        return abi.encode(delta);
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