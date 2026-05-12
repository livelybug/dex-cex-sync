// SPDX-License-Identifier: MIT
pragma solidity ^0.8.24;

import {Test, console} from "forge-std/Test.sol";
import {BTCBeta} from "../contracts/BTCBeta.sol";

contract BTCBetaTest is Test {
    BTCBeta public token;
    address public owner;
    address public alice;
    address public bob;

    function setUp() public {
        owner = address(this);
        token = new BTCBeta();
        alice = makeAddr("alice");
        bob = makeAddr("bob");
    }

    function testDeployment() public view {
        assertEq(token.name(), "BTC-Beta");
        assertEq(token.symbol(), "BTCB");
        assertEq(token.decimals(), 18);
        assertEq(token.owner(), owner);
        assertEq(token.totalSupply(), 0);
        assertEq(token.MAX_SUPPLY(), 21_000_000 * 10 ** 18);
    }

    function testMintByOwner() public {
        uint256 amount = 1_000_000 * 10 ** 18;
        token.mint(alice, amount);
        assertEq(token.balanceOf(alice), amount);
        assertEq(token.totalSupply(), amount);
        assertEq(token.totalMinted(), amount);
    }

    function testMintFailsForNonOwner() public {
        uint256 amount = 1_000_000 * 10 ** 18;
        vm.prank(alice);
        vm.expectRevert();
        token.mint(alice, amount);
    }

    function testMintExceedsMaxSupply() public {
        uint256 maxSupply = token.MAX_SUPPLY();
        token.mint(owner, maxSupply);
        assertEq(token.totalSupply(), maxSupply);

        vm.expectRevert(
            abi.encodeWithSelector(
                BTCBeta.ExceedsMaxSupply.selector,
                1,
                0
            )
        );
        token.mint(alice, 1);
    }

    function testTransfer() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.transfer(bob, 500 * 10 ** 18);

        assertEq(token.balanceOf(alice), 500 * 10 ** 18);
        assertEq(token.balanceOf(bob), 500 * 10 ** 18);
    }

    function testTransferFailsInsufficientBalance() public {
        uint256 amount = 100 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        vm.expectRevert();
        token.transfer(bob, amount + 1);
    }

    function testApproveAndTransferFrom() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 300 * 10 ** 18);

        vm.prank(bob);
        token.transferFrom(alice, bob, 200 * 10 ** 18);

        assertEq(token.balanceOf(alice), 800 * 10 ** 18);
        assertEq(token.balanceOf(bob), 200 * 10 ** 18);
        assertEq(token.allowance(alice, bob), 100 * 10 ** 18);
    }

    function testBurnWithAllowance() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(alice);
        token.approve(bob, 300 * 10 ** 18);

        vm.prank(bob);
        token.burn(alice, 200 * 10 ** 18);

        assertEq(token.balanceOf(alice), 800 * 10 ** 18);
        assertEq(token.totalSupply(), 800 * 10 ** 18);
    }

    function testBurnFailsWithoutAllowance() public {
        uint256 amount = 1000 * 10 ** 18;
        token.mint(alice, amount);

        vm.prank(bob);
        vm.expectRevert();
        token.burn(alice, 200 * 10 ** 18);
    }
}
