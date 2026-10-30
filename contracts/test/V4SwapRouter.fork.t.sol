// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {IERC20} from "@openzeppelin/contracts/token/ERC20/IERC20.sol";
import {V4SwapRouter, IV4PoolManager} from "../contracts/V4SwapRouter.sol";
import {V4LiquidityRouter} from "../contracts/V4LiquidityRouter.sol";

/// @notice V4LiquidityRouter.addLiquidity viewed through its own PoolKey type —
/// the two routers declare structurally identical but nominally distinct keys.
interface ILiquidityRouter {
    struct PoolKey {
        address currency0;
        address currency1;
        uint24 fee;
        int24 tickSpacing;
        address hooks;
    }

    function addLiquidity(
        PoolKey calldata key,
        int24 tickLower,
        int24 tickUpper,
        uint256 liquidity,
        uint256 amount0Max,
        uint256 amount1Max
    ) external returns (int256 delta);
}

/// @notice Draft-era PoolManager exposes no getters; pool state via extsload.
interface IPoolManagerState {
    function extsload(bytes32 slot) external view returns (bytes32);
}

/// @notice Byte-for-byte copy of V4SwapRouter with ONE change: _settleCurrency
/// pulls the owed tokens from the owner BEFORE calling sync(currency) instead
/// of after. On the draft-era Sepolia PoolManager, sync() snapshots the
/// PoolManager's own token balance and settle() credits only what arrived
/// since that snapshot — so tokens transferred before sync() are invisible to
/// settle(), the debit stays open, and unlock() reverts CurrencyNotSettled.
/// The Foundry mocks cannot see this: their settle() just returns msg.value.
contract MisorderedSettleRouter {
    IV4PoolManager public immutable poolManager;
    address public owner;

    int256 private constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    constructor(address _poolManager) {
        poolManager = IV4PoolManager(_poolManager);
        owner = msg.sender;
    }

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
        int128 amount0 = int128(delta >> 128);
        int128 amount1 = int128(delta & INT128_MASK);

        if (amountOutMinimum > 0) {
            if (zeroForOne) {
                require(uint128(amount1) >= amountOutMinimum, "insufficient output");
            } else {
                require(uint128(amount0) >= amountOutMinimum, "insufficient output");
            }
        }

        if (amount0 < 0) {
            _settleCurrency(key.currency0, uint128(-amount0));
        } else if (amount0 > 0) {
            poolManager.take(key.currency0, owner, uint128(amount0));
        }

        if (amount1 < 0) {
            _settleCurrency(key.currency1, uint128(-amount1));
        } else if (amount1 > 0) {
            poolManager.take(key.currency1, owner, uint128(amount1));
        }

        return abi.encode(delta);
    }

    /// @dev THE MISORDERING: transferFrom BEFORE sync. Everything else is
    /// identical to V4SwapRouter._settleCurrency.
    function _settleCurrency(address currency, uint256 amount) internal {
        if (currency == address(0)) {
            poolManager.settle{value: amount}();
        } else {
            IERC20(currency).transferFrom(owner, address(poolManager), amount);
            poolManager.sync(currency);
            poolManager.settle();
        }
    }
}

/// @title V4SwapRouter fork test (issue #32)
/// @notice Pins the sync -> transferFrom -> settle ordering against the REAL
/// draft-era Sepolia PoolManager bytecode, which the Foundry mocks cannot do.
/// Forked at block 11933764 — the pre-seed pin used by e2e-fork-v4-liquidity.ts
/// (the pools are EMPTY there, first live seeding tx landed at 11933765) — so
/// the test seeds the btcUsdt pool itself exactly like e2e-fork-v4-swap.ts.
/// Skips cleanly (green suite + SKIP marker) when SEPOLIA_RPC_URL is unset.
contract V4SwapRouterForkTest is Test {
    // Sepolia constants, mirrored from contracts/scripts/e2e-fork-v4-swap.ts
    address constant POOL_MANAGER = 0xE03A1074c86CFeDd5C142C4F04F1a1536e203543;
    // EOA holding all Beta tokens — impersonated on the fork (prank needs no key)
    address constant TOKEN_OWNER = 0x338cC641Ef5c36B13A5425b25778E802b9cd51d3;
    address constant BTCB = 0x5dF79d441D399BAdCf629B19c045d5ECF4C2326B;
    address constant USDTB = 0x921368666E8BeaD92fE8548C1F95004e3f1AF07e;

    uint256 constant FORK_BLOCK = 11933764;

    int24 constant TICK_LOWER = -887220; // full range for tick spacing 60
    int24 constant TICK_UPPER = 887220;

    uint160 constant MIN_SQRT_RATIO = 4295128739;
    uint160 constant MAX_SQRT_RATIO = 1461446703485210103287273052203988822378723970342;
    uint256 constant Q96 = 1 << 96;

    // Seed amounts = LIQ_AMOUNTS in e2e-fork-v4-liquidity.ts
    uint256 constant AMOUNT_BTCB = 0.01e18;
    uint256 constant AMOUNT_USDTB = 2000e18;

    // NEGATIVE amountSpecified = exact-input on this draft-era bytecode
    int256 constant SWAP_AMOUNT = -1e14; // 0.0001 BTCB
    uint160 constant SQRT_PRICE_LIMIT = 4295128740; // MIN_SQRT_RATIO + 1

    // Draft-era PoolManager CurrencyNotSettled selector (pinned by e2e-fork-v4-swap.ts)
    bytes4 constant CURRENCY_NOT_SETTLED = 0x5212cba1;

    int256 constant INT128_MASK = 0xffffffffffffffffffffffffffffffff;

    IV4PoolManager.PoolKey key;
    ILiquidityRouter.PoolKey liqKey;

    function setUp() public {
        key = IV4PoolManager.PoolKey({
            currency0: BTCB,
            currency1: USDTB,
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });
        liqKey = ILiquidityRouter.PoolKey({
            currency0: BTCB,
            currency1: USDTB,
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });
    }

    /// @dev SEPOLIA_RPC_URL or skip with a green suite. Foundry fork tests must
    /// not break offline `forge test`.
    function _rpcUrlOrSkip() internal returns (string memory) {
        string memory rpcUrl = vm.envExists("SEPOLIA_RPC_URL") ? vm.envString("SEPOLIA_RPC_URL") : "";
        vm.skip(bytes(rpcUrl).length == 0, "SEPOLIA_RPC_URL not set");
        return rpcUrl;
    }

    function test_ExecuteSwap_Succeeds() public {
        vm.createSelectFork(_rpcUrlOrSkip(), FORK_BLOCK);
        _seedBtcUsdtPool();

        vm.startPrank(TOKEN_OWNER);
        V4SwapRouter router = new V4SwapRouter(POOL_MANAGER);
        IERC20(BTCB).approve(address(router), type(uint256).max);
        IERC20(USDTB).approve(address(router), type(uint256).max);

        uint256 btcBefore = IERC20(BTCB).balanceOf(TOKEN_OWNER);
        uint256 usdtBefore = IERC20(USDTB).balanceOf(TOKEN_OWNER);

        // Check selector + both indexed currencies; delta (non-indexed) is
        // asserted below via the return value instead.
        vm.expectEmit(true, true, true, false, address(router));
        emit V4SwapRouter.SwapExecuted(BTCB, USDTB, 3000, 60, true, SWAP_AMOUNT, SQRT_PRICE_LIMIT, 0, 0);
        int256 delta = router.executeSwap(key, true, SWAP_AMOUNT, SQRT_PRICE_LIMIT, 0);
        vm.stopPrank();

        // Exact-input: amount0 = -SWAP_AMOUNT exactly owed, amount1 > 0 received
        assertEq(int256(int128(delta >> 128)), SWAP_AMOUNT, "amount0");
        assertGt(int256(int128(delta & INT128_MASK)), 0, "amount1");

        // Owner paid exactly SWAP_AMOUNT BTCB and received USDTB
        assertEq(IERC20(BTCB).balanceOf(TOKEN_OWNER), btcBefore - 1e14, "BTCB moved");
        assertGt(IERC20(USDTB).balanceOf(TOKEN_OWNER), usdtBefore, "USDTB moved");
    }

    function test_MisorderedSettle_Reverts() public {
        vm.createSelectFork(_rpcUrlOrSkip(), FORK_BLOCK);
        _seedBtcUsdtPool();

        vm.startPrank(TOKEN_OWNER);
        MisorderedSettleRouter bad = new MisorderedSettleRouter(POOL_MANAGER);
        IERC20(BTCB).approve(address(bad), type(uint256).max);
        IERC20(USDTB).approve(address(bad), type(uint256).max);

        // Same pool, same swap as the success test — only the settle ordering
        // differs, and real bytecode rejects it with CurrencyNotSettled.
        vm.expectRevert(CURRENCY_NOT_SETTLED);
        bad.executeSwap(key, true, SWAP_AMOUNT, SQRT_PRICE_LIMIT, 0);
        vm.stopPrank();
    }

    /// @dev Seed the empty btcUsdt pool via a fresh V4LiquidityRouter the way
    /// e2e-fork-v4-swap.ts does, from the impersonated token owner.
    function _seedBtcUsdtPool() internal {
        vm.deal(TOKEN_OWNER, 10 ether);
        vm.startPrank(TOKEN_OWNER);
        V4LiquidityRouter liq = new V4LiquidityRouter(POOL_MANAGER);
        IERC20(BTCB).approve(address(liq), type(uint256).max);
        IERC20(USDTB).approve(address(liq), type(uint256).max);

        // Pool state base = keccak256(poolId . bytes32(uint256(6)))
        bytes32 poolId = keccak256(abi.encode(BTCB, USDTB, uint24(3000), int24(60), address(0)));
        uint256 base = uint256(keccak256(abi.encodePacked(poolId, bytes32(uint256(6)))));
        IPoolManagerState pm = IPoolManagerState(POOL_MANAGER);

        uint160 sqrtP = uint160(uint256(pm.extsload(bytes32(base))) & ((1 << 160) - 1));
        uint256 liquidity = _fullRangeLiquidity(sqrtP, AMOUNT_BTCB, AMOUNT_USDTB);
        ILiquidityRouter(address(liq)).addLiquidity(
            liqKey,
            TICK_LOWER,
            TICK_UPPER,
            liquidity,
            (AMOUNT_BTCB * 11) / 10,
            (AMOUNT_USDTB * 11) / 10
        );
        vm.stopPrank();

        // Liquidity sits at draft-era Pool.State slot base+3 (pinned by
        // e2e-fork-v4-liquidity.ts) — the swap below is meaningless without it.
        uint256 liquiditySlot = uint256(pm.extsload(bytes32(base + 3))) & ((1 << 128) - 1);
        assertGt(liquiditySlot, 0, "seed failed: liquidity slot is 0");
    }

    /// @dev min(L0, L1) for a full-range position, same formula as the e2e
    /// harnesses (multiplications reordered so intermediates stay < 2^256).
    function _fullRangeLiquidity(uint160 sqrtP, uint256 a0, uint256 a1) internal pure returns (uint256) {
        require(sqrtP > MIN_SQRT_RATIO && sqrtP < MAX_SQRT_RATIO, "sqrtP out of range");
        uint256 l0 = ((a0 * sqrtP) / Q96) * MAX_SQRT_RATIO / (MAX_SQRT_RATIO - sqrtP);
        uint256 l1 = (a1 * Q96) / (sqrtP - MIN_SQRT_RATIO);
        return l0 < l1 ? l0 : l1;
    }
}
