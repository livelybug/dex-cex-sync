// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";

/// @notice Minimal V4 PoolManager interface for liquidity management.
interface IV4PoolManager {
    struct PoolKey {
        address currency0;
        address currency1;
        uint24 fee;
        int24 tickSpacing;
        address hooks;
    }

    struct ModifyLiquidityParams {
        int24 tickLower;
        int24 tickUpper;
        int256 liquidityDelta;
        bytes32 salt;
    }

    function unlock(bytes calldata data) external returns (bytes memory);

    function modifyLiquidity(
        PoolKey calldata key,
        ModifyLiquidityParams calldata params,
        bytes calldata hookData
    ) external returns (int256 delta);

    function sync(address currency) external;

    function settle() external payable returns (uint256 paid);

    function take(address currency, address to, uint256 amount) external;
}

/// @title V4 Liquidity Router
/// @notice Adds liquidity to V4 PoolManager pools via the unlock/settle callback pattern.
contract V4LiquidityRouter {
    IV4PoolManager public immutable poolManager;
    address public owner;

    int256 private constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    /// @notice Emitted after a successful liquidity add.
    /// @notice The delta field is the packed draft-era BalanceDelta: upper 128 bits = amount0,
    /// lower 128 bits = amount1, each a signed int128 (negative = owed by the owner).
    event LiquidityAdded(
        address indexed currency0,
        address indexed currency1,
        uint24 fee,
        int24 tickSpacing,
        int24 tickLower,
        int24 tickUpper,
        uint256 liquidity,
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

    /// @notice Add liquidity to a V4 pool. Only owner (Keeper) can call.
    /// @param key The pool key
    /// @param tickLower Lower tick bound of the position
    /// @param tickUpper Upper tick bound of the position
    /// @param liquidity Liquidity amount to add (must be > 0)
    /// @param amount0Max Maximum currency0 the owner will pay (slippage protection)
    /// @param amount1Max Maximum currency1 the owner will pay (slippage protection)
    /// @return delta Packed draft-era BalanceDelta: upper 128 bits = amount0, lower 128 bits = amount1,
    /// each a signed int128 (negative = owed by the owner)
    function addLiquidity(
        IV4PoolManager.PoolKey calldata key,
        int24 tickLower,
        int24 tickUpper,
        uint256 liquidity,
        uint256 amount0Max,
        uint256 amount1Max
    ) external returns (int256 delta) {
        require(msg.sender == owner, "only owner");
        require(liquidity > 0, "zero liquidity");
        require(tickLower < tickUpper, "tickLower >= tickUpper");
        require(key.currency0 < key.currency1, "currency0 >= currency1");
        require(
            tickLower % key.tickSpacing == 0 && tickUpper % key.tickSpacing == 0,
            "ticks misaligned"
        );

        bytes memory data = abi.encode(key, tickLower, tickUpper, liquidity, amount0Max, amount1Max);
        delta = abi.decode(poolManager.unlock(data), (int256));
    }

    /// @notice Called by PoolManager during unlock.
    function unlockCallback(bytes calldata data) external returns (bytes memory) {
        require(msg.sender == address(poolManager), "not poolManager");

        (
            IV4PoolManager.PoolKey memory key,
            int24 tickLower,
            int24 tickUpper,
            uint256 liquidity,
            uint256 amount0Max,
            uint256 amount1Max
        ) = abi.decode(data, (IV4PoolManager.PoolKey, int24, int24, uint256, uint256, uint256));

        IV4PoolManager.ModifyLiquidityParams memory params = IV4PoolManager.ModifyLiquidityParams({
            tickLower: tickLower,
            tickUpper: tickUpper,
            liquidityDelta: int256(liquidity),
            salt: bytes32(0)
        });

        int256 delta = poolManager.modifyLiquidity(key, params, "");

        // Unpack BalanceDelta: upper 128 bits = amount0, lower 128 bits = amount1
        // For a liquidity add both amounts are negative: the owner owes (is debited) both currencies
        int128 amount0 = int128(delta >> 128);
        int128 amount1 = int128(delta & INT128_MASK);

        // Slippage check + settle each owed currency from the owner
        if (amount0 < 0) {
            require(uint128(-amount0) <= amount0Max, "amount0 exceeds max");
            _settleCurrency(key.currency0, uint128(-amount0));
        }

        if (amount1 < 0) {
            require(uint128(-amount1) <= amount1Max, "amount1 exceeds max");
            _settleCurrency(key.currency1, uint128(-amount1));
        }

        emit LiquidityAdded(
            key.currency0,
            key.currency1,
            key.fee,
            key.tickSpacing,
            tickLower,
            tickUpper,
            liquidity,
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
