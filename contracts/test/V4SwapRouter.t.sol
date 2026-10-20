// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test} from "forge-std/Test.sol";
import {V4SwapRouter, IV4PoolManager} from "../contracts/V4SwapRouter.sol";

/// @notice The callback interface the router must implement, as the real PoolManager sees it.
interface IUnlockCallback {
    function unlockCallback(bytes calldata data) external returns (bytes memory);
}

/// @notice Minimal PoolManager mock: unlock calls the router back, swap records
/// its arguments and returns a BalanceDelta packed from configured amounts.
contract MockPoolManager {
    IV4PoolManager.PoolKey public lastKey;
    IV4PoolManager.SwapParams public lastParams;
    bytes public lastHookData;
    uint256 public settleCount;
    mapping(address => uint256) public syncCount;

    int128 public delta0;
    int128 public delta1;

    address public lastTakeCurrency;
    address public lastTakeTo;
    uint256 public lastTakeAmount;

    function setDelta(int128 _delta0, int128 _delta1) external {
        delta0 = _delta0;
        delta1 = _delta1;
    }

    /// @dev Pack two signed amounts into a BalanceDelta-style int256.
    function pack(int128 amount0, int128 amount1) public pure returns (int256) {
        return int256((uint256(uint128(amount0)) << 128) | uint128(amount1));
    }

    function unlock(bytes calldata data) external returns (bytes memory) {
        return IUnlockCallback(msg.sender).unlockCallback(data);
    }

    function swap(
        IV4PoolManager.PoolKey calldata key,
        IV4PoolManager.SwapParams calldata params,
        bytes calldata hookData
    ) external returns (int256 delta) {
        lastKey = key;
        lastParams = params;
        lastHookData = hookData;
        delta = pack(delta0, delta1);
    }

    function sync(address currency) external {
        syncCount[currency]++;
    }

    function settle() external payable returns (uint256 paid) {
        settleCount++;
        paid = msg.value;
    }

    function take(address currency, address to, uint256 amount) external {
        lastTakeCurrency = currency;
        lastTakeTo = to;
        lastTakeAmount = amount;
    }
}

/// @notice Minimal ERC20 used to observe the router's pulls from the owner.
contract MockERC20 {
    mapping(address => uint256) public balanceOf;
    mapping(address => mapping(address => uint256)) public allowance;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function transfer(address to, uint256 amount) external returns (bool) {
        balanceOf[msg.sender] -= amount;
        balanceOf[to] += amount;
        return true;
    }

    function approve(address spender, uint256 amount) external returns (bool) {
        allowance[msg.sender][spender] = amount;
        return true;
    }

    function transferFrom(address from, address to, uint256 amount) external returns (bool) {
        allowance[from][msg.sender] -= amount;
        balanceOf[from] -= amount;
        balanceOf[to] += amount;
        return true;
    }
}

/// @notice ERC20 that signals failure by returning false instead of reverting.
contract FalseReturnERC20 {
    mapping(address => uint256) public balanceOf;
    mapping(address => mapping(address => uint256)) public allowance;

    function mint(address to, uint256 amount) external {
        balanceOf[to] += amount;
    }

    function approve(address spender, uint256 amount) external returns (bool) {
        allowance[msg.sender][spender] = amount;
        return true;
    }

    function transfer(address, uint256) external pure returns (bool) {
        return false;
    }

    function transferFrom(address, address, uint256) external pure returns (bool) {
        return false;
    }
}

contract V4SwapRouterTest is Test {
    V4SwapRouter public router;
    MockPoolManager public poolManager;
    MockERC20 public token0;
    MockERC20 public token1;
    address public owner;
    address public alice;

    IV4PoolManager.PoolKey key;

    // V4 price-limit bounds (MIN/MAX_SQRT_RATIO offset by one so the swap is not capped)
    uint160 public constant MIN_SQRT_LIMIT = 4295128740;
    uint160 public constant MAX_SQRT_LIMIT =
        1461446703485210103287273052203988822378723970341;

    function setUp() public {
        owner = address(this);
        alice = makeAddr("alice");

        poolManager = new MockPoolManager();
        router = new V4SwapRouter(address(poolManager));
        token0 = new MockERC20();
        token1 = new MockERC20();
        token0.mint(owner, 1_000_000e18);
        token1.mint(owner, 1_000_000e18);
        token0.approve(address(router), type(uint256).max);
        token1.approve(address(router), type(uint256).max);

        key = IV4PoolManager.PoolKey({
            currency0: address(token0),
            currency1: address(token1),
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });
    }

    function testExecuteSwapZeroForOneHappyPath() public {
        // zeroForOne=true: owe currency0 (delta0 < 0), receive currency1 (delta1 > 0)
        poolManager.setDelta(-1e18, 2e18);
        int256 expectedDelta = poolManager.pack(-1e18, 2e18);

        vm.expectEmit(true, true, true, true, address(router));
        emit V4SwapRouter.SwapExecuted(
            address(token0), address(token1), 3000, 60, true, 1e18, MIN_SQRT_LIMIT, 2e18, expectedDelta
        );

        // amountOutMinimum exactly equals the output: the boundary must pass
        int256 delta = router.executeSwap(key, true, 1e18, MIN_SQRT_LIMIT, 2e18);
        assertEq(delta, expectedDelta);

        // swap received the exact pool key
        (address currency0, address currency1, uint24 fee, int24 tickSpacing, address hooks) =
            poolManager.lastKey();
        assertEq(currency0, address(token0));
        assertEq(currency1, address(token1));
        assertEq(fee, 3000);
        assertEq(tickSpacing, 60);
        assertEq(hooks, address(0));

        // ...and the exact swap parameters
        (bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96) = poolManager.lastParams();
        assertTrue(zeroForOne);
        assertEq(amountSpecified, 1e18);
        assertEq(sqrtPriceLimitX96, MIN_SQRT_LIMIT);
        assertEq(poolManager.lastHookData().length, 0);

        // The router pulled exactly the owed currency0 from the owner straight to
        // the PoolManager after sync(): sync, transferFrom owner -> PoolManager, settle.
        assertEq(token0.balanceOf(owner), 1_000_000e18 - 1e18);
        assertEq(token0.balanceOf(address(poolManager)), 1e18);
        assertEq(token0.balanceOf(address(router)), 0);
        assertEq(poolManager.syncCount(address(token0)), 1);
        assertEq(poolManager.syncCount(address(token1)), 0);
        assertEq(poolManager.settleCount(), 1);

        // The currency1 credit was taken to the owner (not the router); the mock's
        // take() only records, so token1 balances are unchanged
        assertEq(poolManager.lastTakeCurrency(), address(token1));
        assertEq(poolManager.lastTakeTo(), owner);
        assertEq(poolManager.lastTakeAmount(), 2e18);
        assertEq(token1.balanceOf(owner), 1_000_000e18);
    }

    function testExecuteSwapOneForZeroHappyPath() public {
        // zeroForOne=false: receive currency0 (delta0 > 0), owe currency1 (delta1 < 0)
        poolManager.setDelta(2e18, -3e18);
        int256 expectedDelta = poolManager.pack(2e18, -3e18);

        vm.expectEmit(true, true, true, true, address(router));
        emit V4SwapRouter.SwapExecuted(
            address(token0), address(token1), 3000, 60, false, 3e18, MAX_SQRT_LIMIT, 2e18, expectedDelta
        );

        int256 delta = router.executeSwap(key, false, 3e18, MAX_SQRT_LIMIT, 2e18);
        assertEq(delta, expectedDelta);

        // swap received the exact swap parameters
        (bool zeroForOne, int256 amountSpecified, uint160 sqrtPriceLimitX96) = poolManager.lastParams();
        assertFalse(zeroForOne);
        assertEq(amountSpecified, 3e18);
        assertEq(sqrtPriceLimitX96, MAX_SQRT_LIMIT);

        // Mirror settle: currency1 owed flows owner -> PoolManager after sync()
        assertEq(token1.balanceOf(owner), 1_000_000e18 - 3e18);
        assertEq(token1.balanceOf(address(poolManager)), 3e18);
        assertEq(token1.balanceOf(address(router)), 0);
        assertEq(poolManager.syncCount(address(token0)), 0);
        assertEq(poolManager.syncCount(address(token1)), 1);
        assertEq(poolManager.settleCount(), 1);

        // The currency0 credit was taken to the owner
        assertEq(poolManager.lastTakeCurrency(), address(token0));
        assertEq(poolManager.lastTakeTo(), owner);
        assertEq(poolManager.lastTakeAmount(), 2e18);
        assertEq(token0.balanceOf(owner), 1_000_000e18);
    }

    function testExecuteSwapInsufficientOutputZeroForOne() public {
        // Output (currency1) is 5e17, minimum demanded is 6e17
        poolManager.setDelta(-1e18, 5e17);
        vm.expectRevert("insufficient output");
        router.executeSwap(key, true, 1e18, MIN_SQRT_LIMIT, 6e17);
    }

    function testExecuteSwapInsufficientOutputOneForZero() public {
        // Output (currency0) is 5e17, minimum demanded is 6e17
        poolManager.setDelta(5e17, -1e18);
        vm.expectRevert("insufficient output");
        router.executeSwap(key, false, 1e18, MAX_SQRT_LIMIT, 6e17);
    }

    function testExecuteSwapFailsForNonOwner() public {
        vm.prank(alice);
        vm.expectRevert("only owner");
        router.executeSwap(key, true, 1e18, MIN_SQRT_LIMIT, 0);
    }

    function testUnlockCallbackFailsForNonPoolManager() public {
        vm.prank(alice);
        vm.expectRevert("not poolManager");
        router.unlockCallback("");
    }

    function testExecuteSwapRevertsWhenTransferFromReturnsFalse() public {
        FalseReturnERC20 badToken = new FalseReturnERC20();
        badToken.mint(owner, 1_000_000e18);
        badToken.approve(address(router), type(uint256).max);
        IV4PoolManager.PoolKey memory badKey = IV4PoolManager.PoolKey({
            currency0: address(badToken),
            currency1: address(token1),
            fee: 3000,
            tickSpacing: 60,
            hooks: address(0)
        });

        // owe currency0: the router settles it with transferFrom, which returns false
        poolManager.setDelta(-1e18, 2e18);
        vm.expectRevert(bytes("transferFrom failed"));
        router.executeSwap(badKey, true, 1e18, MIN_SQRT_LIMIT, 0);
    }

    function testRecoverTokensRevertsWhenTransferReturnsFalse() public {
        FalseReturnERC20 badToken = new FalseReturnERC20();
        badToken.mint(address(router), 1e18);
        vm.expectRevert(bytes("token transfer failed"));
        router.recoverTokens(address(badToken), 1e18);
    }

    function testRecoverTokensHappyPath() public {
        token0.mint(address(router), 1e18);
        router.recoverTokens(address(token0), 1e18);
        assertEq(token0.balanceOf(address(router)), 0);
        assertEq(token0.balanceOf(owner), 1_000_000e18 + 1e18);
    }

    function testRecoverTokensFailsForNonOwner() public {
        vm.prank(alice);
        vm.expectRevert("only owner");
        router.recoverTokens(address(token0), 1e18);
    }
}
